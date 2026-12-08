package runcontext

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"sync"
)

// #415: a run writes its checkpoint record again on every save, and the record carries the run's growing
// transcript, so a storage pass over the whole record makes each save cost in proportion to the whole run.
//
// The storage pass (guardRecord) scans each selected member on its own: the guard's marked call on that
// member's JSON text, with a work budget and a match workspace of its own. Members are not matched across
// one another. What one member's call depends on beyond its own bytes is the guard: its mode and patterns,
// and the labels it has emitted, because the marked call keeps a label it emitted whole and scans one it did
// not like any other text. The guard only ever adds to that set, and a member's own redactions add to it
// while the member is scanned, so the set at the start of the member's call is what decides.
//
// recordGuardCache holds, for one writer, what the pass left of each member already scanned. It serves that
// again only for byte-identical member text (its SHA-256), under the same guard (the same instance, mode and
// patterns) and the same records policy, and only while none of the labels the member held, unemitted when it
// was scanned, has been emitted since. Any change of guard or policy drops every entry. A refusal is never
// held: the member is scanned again, and refuses again, on the next pass. Only this package's OutputGuard is
// cached, since only its state is known here; any other guard is scanned in full on every pass.
type recordGuardCache struct {
	mu       sync.Mutex
	guard    *OutputGuard
	identity string
	policy   RecordsPolicy
	entries  map[[sha256.Size]byte]*recordGuardEntry
	used     map[[sha256.Size]byte]bool
	held     int
	// scanned counts the member bytes this cache's passes handed the guard to scan (#415 tests read it).
	scanned int
}

type recordGuardEntry struct {
	clean   json.RawMessage // what the pass left of the member; nil where it left the member's bytes as they were
	figures map[string]int64
	pending []string // labels in the member that the guard had not emitted when the member was scanned
	size    int
}

// The cache is bounded: a member that does not fit is scanned on every pass, as before.
const (
	recordGuardCacheEntries = 1 << 16
	recordGuardCacheBytes   = 32 << 20
)

// recordGuardIdentity names what the guard's marked call reads of the guard besides its emitted labels.
// The caller holds g.mu.
func recordGuardIdentity(g *OutputGuard) string {
	var out strings.Builder
	out.WriteString(g.Mode)
	for _, p := range g.patterns {
		out.WriteByte(0)
		out.WriteString(p.name)
		out.WriteByte(0)
		out.WriteString(p.pattern.Source)
		if p.pattern.IgnoreCase {
			out.WriteString("\x00i")
		}
	}
	return out.String()
}

// begin opens one pass over a record. It reports false, and the pass scans every member as before, where
// there is no cache, redaction on store is off, the guard is not this package's output guard, or another
// pass holds the cache. A guard or policy other than the one the entries were made under drops them all.
func (c *recordGuardCache) begin(guard RecordGuard, policy RecordsPolicy) bool {
	if c == nil || !policy.RedactOnStore {
		return false
	}
	g, ok := guard.(*OutputGuard)
	if !ok || g == nil || !c.mu.TryLock() {
		return false
	}
	g.mu.Lock()
	identity := recordGuardIdentity(g)
	g.mu.Unlock()
	if c.entries == nil || c.guard != g || c.identity != identity || c.policy != policy {
		c.guard, c.identity, c.policy = g, identity, policy
		c.entries = map[[sha256.Size]byte]*recordGuardEntry{}
		c.held = 0
	}
	c.used = map[[sha256.Size]byte]bool{}
	return true
}

// end closes the pass. A complete pass drops the entries it did not use, so the cache holds no more than
// the members of the latest record.
func (c *recordGuardCache) end(complete bool) {
	if complete {
		for key, entry := range c.entries {
			if !c.used[key] {
				c.held -= entry.size
				delete(c.entries, key)
			}
		}
	}
	c.used = nil
	c.mu.Unlock()
}

// member is the storage pass over one selected member (guardRecordMember), served from the cache where the
// entry for these bytes still holds. A nil cache scans.
func (c *recordGuardCache) member(guard RecordGuard, raw json.RawMessage, figures *RecordMarker) (json.RawMessage, error) {
	if c == nil {
		return guardRecordMember(guard, raw, figures)
	}
	key := sha256.Sum256(raw)
	if entry := c.entries[key]; entry != nil {
		if c.fresh(entry) {
			c.used[key] = true
			for name, n := range entry.figures {
				figures.Redactions[name] += n
			}
			if entry.clean == nil {
				return raw, nil
			}
			return entry.clean, nil
		}
		c.held -= entry.size
		delete(c.entries, key)
	}
	pending, ok := c.unemitted(raw)
	marker := &RecordMarker{Redactions: map[string]int64{}}
	c.scanned += len(raw)
	clean, err := guardRecordMember(guard, raw, marker)
	if err != nil {
		return nil, err
	}
	for name, n := range marker.Redactions {
		figures.Redactions[name] += n
	}
	if !ok {
		return clean, nil
	}
	entry := &recordGuardEntry{figures: marker.Redactions, pending: pending, size: 128}
	if !bytes.Equal(clean, raw) {
		entry.clean = clean
		entry.size += len(clean)
	}
	for _, label := range pending {
		entry.size += len(label)
	}
	if len(c.entries) < recordGuardCacheEntries && c.held+entry.size <= recordGuardCacheBytes {
		c.entries[key] = entry
		c.held += entry.size
		c.used[key] = true
	}
	return clean, nil
}

// fresh reports whether the guard would leave the entry's member as it did: none of the labels the member
// held unemitted at its scan has been emitted since. It then marks emitted what the member's scan emitted.
func (c *recordGuardCache) fresh(entry *recordGuardEntry) bool {
	g := c.guard
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, label := range entry.pending {
		if g.emittedLabels[label] {
			return false
		}
	}
	// Redundant defence: a member whose scan emitted a label held it unemitted when it was scanned, so the
	// label is already in the set when no pending label has been emitted since (the guard's set only grows).
	// It is kept so that the cache never leaves the guard's set short of what a full scan leaves.
	for name := range entry.figures {
		g.emittedLabels["[redacted: "+name+"]"] = true
	}
	return true
}

// unemitted lists the labels in the member's strings and keys, as the guard's marked call reads them, that
// the guard has not emitted yet. It reports false where the text does not decode, which the guard refuses.
// It is read before the member's call: a label emitted between the two is listed, and the next pass scans.
func (c *recordGuardCache) unemitted(raw json.RawMessage) ([]string, bool) {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil || !json.Valid(raw) {
		return nil, false
	}
	found := map[string]bool{}
	var walk func(any)
	text := func(s string) {
		for _, label := range recordGuardLabel.FindAllString(s, -1) {
			found[label] = true
		}
	}
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			text(x)
		case []any:
			for _, item := range x {
				walk(item)
			}
		case map[string]any:
			for k, item := range x {
				text(k)
				walk(item)
			}
		}
	}
	walk(value)
	g := c.guard
	g.mu.Lock()
	defer g.mu.Unlock()
	pending := []string{}
	for label := range found {
		if !g.emittedLabels[label] {
			pending = append(pending, label)
		}
	}
	return pending, true
}
