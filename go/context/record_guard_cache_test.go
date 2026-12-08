package runcontext

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"
)

// #415 tests: the storage pass served from a writer's cache writes the record a full scan writes.

var recordCacheNow = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func recordCacheGuard(t *testing.T, extra ...OutputPattern) *OutputGuard {
	t.Helper()
	patterns := append([]OutputPattern{
		{Name: "synth-key", Pattern: "SYNTH-[0-9]{6}"},
		{Name: "label-word", Pattern: "redacted"},
	}, extra...)
	counts := map[string]int64{}
	guard, err := NewOutputGuard(PolicyMembers{"outputPatterns": {Value: patterns}}, func() map[string]int64 { return counts })
	if err != nil {
		t.Fatal(err)
	}
	return guard
}

type recordCacheRun struct {
	rng      *rand.Rand
	entries  []string
	inputs   []string
	results  []string
	headline string
}

func (r *recordCacheRun) piece() string {
	words := []string{"alpha", "beta", "gamma", "token-7", "note", "[redacted: synth-key]", "[redacted: token]", "redacted", "SYNTH-" + fmt.Sprintf("%06d", r.rng.Intn(1000000))}
	var out strings.Builder
	for i := 0; i < 3+r.rng.Intn(12); i++ {
		if i > 0 {
			out.WriteByte(' ')
		}
		word := words[r.rng.Intn(4)]
		if r.rng.Intn(5) == 0 {
			word = words[4+r.rng.Intn(len(words)-4)]
		}
		out.WriteString(word)
	}
	return out.String()
}

// step grows the run by one save: new members, and now and then a secret or a label appended to an old one.
func (r *recordCacheRun) step() {
	r.entries = append(r.entries, r.piece())
	r.inputs = append(r.inputs, r.piece())
	r.results = append(r.results, strings.Repeat("filler ", r.rng.Intn(40))+r.piece())
	if r.rng.Intn(2) == 0 {
		i := r.rng.Intn(len(r.entries))
		r.entries[i] += " " + r.piece()
	}
	if r.rng.Intn(3) == 0 {
		i := r.rng.Intn(len(r.results))
		r.results[i] += " SYNTH-" + fmt.Sprintf("%06d", r.rng.Intn(1000000))
	}
	if r.rng.Intn(4) == 0 {
		r.headline = r.piece()
	}
}

func (r *recordCacheRun) value(t *testing.T) *Value {
	t.Helper()
	entries := []any{}
	for i, text := range r.entries {
		entries = append(entries, map[string]any{"label": fmt.Sprintf("entry:%d", i), "value": map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "text", "text": text},
			map[string]any{"type": "tool-call", "toolName": "lookup", "input": map[string]any{"q": r.inputs[i], r.inputs[i]: i}},
		}}})
	}
	dispatches := []any{}
	for i, result := range r.results {
		dispatches = append(dispatches, map[string]any{"id": fmt.Sprintf("d%d", i), "result": result})
	}
	raw, err := json.Marshal(map[string]any{"id": "run-1", "status": "running", "text": r.headline, "context": map[string]any{"entries": entries}, "durable": map[string]any{"dispatches": dispatches}})
	if err != nil {
		t.Fatal(err)
	}
	value, err := ParseJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func emittedLabelsOf(g *OutputGuard) map[string]bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := map[string]bool{}
	for label := range g.emittedLabels {
		out[label] = true
	}
	return out
}

// Over randomized runs growing save by save, the cached pass and a full scan write the same bytes and leave
// their guards with the same emitted labels, through a guard change, a policy change and redaction on store
// switched off and on again, with labels emitted between saves by the guard's live calls.
func TestRecordGuardCacheWritesTheFullScanRecord(t *testing.T) {
	for seed := int64(1); seed <= 12; seed++ {
		rng := rand.New(rand.NewSource(seed))
		run := &recordCacheRun{rng: rng, headline: "start"}
		incremental, full := recordCacheGuard(t), recordCacheGuard(t)
		policy := RecordDefaults
		cache := &recordGuardCache{}
		hits := 0
		for save := 0; save < 40; save++ {
			run.step()
			switch save {
			case 15:
				// The guard changes: a pattern that old members match.
				incremental, full = recordCacheGuard(t, OutputPattern{Name: "token", Pattern: "token-[0-9]"}), recordCacheGuard(t, OutputPattern{Name: "token", Pattern: "token-[0-9]"})
			case 22:
				policy.RetainDays = 30
			case 27:
				policy.RedactOnStore = false
			case 29:
				policy.RedactOnStore = true
			}
			if rng.Intn(3) == 0 {
				live := run.piece()
				a, errA := incremental.Text(live, "message", false)
				b, errB := full.Text(live, "message", false)
				if a != b || (errA == nil) != (errB == nil) {
					t.Fatalf("seed %d save %d: live calls differ", seed, save)
				}
			}
			before := cache.scanned
			got, err := writeRecord(CheckpointSchema, run.value(t), policy, incremental, recordCacheNow, "", cache)
			if err != nil {
				t.Fatalf("seed %d save %d: %v", seed, save, err)
			}
			want, err := writeRecord(CheckpointSchema, run.value(t), policy, full, recordCacheNow, "", nil)
			if err != nil {
				t.Fatalf("seed %d save %d: %v", seed, save, err)
			}
			if !bytes.Equal(got.JSON(), want.JSON()) {
				t.Fatalf("seed %d save %d: the cached pass wrote\n%s\nwhere a full scan writes\n%s", seed, save, got.JSON(), want.JSON())
			}
			if !reflect.DeepEqual(emittedLabelsOf(incremental), emittedLabelsOf(full)) {
				t.Fatalf("seed %d save %d: emitted labels differ", seed, save)
			}
			if policy.RedactOnStore && cache.scanned-before < len(run.value(t).JSON())/4 {
				hits++
			}
		}
		if hits == 0 {
			t.Fatalf("seed %d: no save was served from the cache", seed)
		}
	}
}

// A label in a member that the guard had not emitted when the member was scanned decides the member's form
// once the guard emits it: the cache scans that member again.
func TestRecordGuardCacheRescansAMemberWhoseLabelIsEmitted(t *testing.T) {
	guard, full := recordCacheGuard(t), recordCacheGuard(t)
	cache := &recordGuardCache{}
	value := ObjectOf("text", String("before [redacted: synth-key] after"))
	first, err := writeRecord(CritiqueSchema, value, RecordDefaults, guard, recordCacheNow, "", cache)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(first.JSON()), "[[redacted: label-word]: synth-key]") {
		t.Fatalf("an unemitted label is scanned as text: %s", first.JSON())
	}
	for _, g := range []*OutputGuard{guard, full} {
		if _, err := g.Text("SYNTH-123456", "message", false); err != nil {
			t.Fatal(err)
		}
	}
	got, err := writeRecord(CritiqueSchema, value, RecordDefaults, guard, recordCacheNow, "", cache)
	if err != nil {
		t.Fatal(err)
	}
	want, err := WriteRecord(CritiqueSchema, value, RecordDefaults, full, recordCacheNow, "")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.JSON(), want.JSON()) || !strings.Contains(string(got.JSON()), "before [redacted: synth-key] after") {
		t.Fatalf("got %s, want %s", got.JSON(), want.JSON())
	}
}

// A label that appears only in an object key decides the member's form once the guard emits it, as one in a
// value does (agent#423): the cache scans that member again and writes what a full scan writes.
func TestRecordGuardCacheRescansAMemberWhoseKeyHoldsAnEmittedLabel(t *testing.T) {
	guard, full := recordCacheGuard(t), recordCacheGuard(t)
	cache := &recordGuardCache{}
	raw := []byte(`{"id":"run-1","status":"running","text":"start","durable":{"dispatches":[{"id":"d0","request":{"before [redacted: synth-key] after":1}}]}}`)
	value, err := ParseJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	first, err := writeRecord(CheckpointSchema, value, RecordDefaults, guard, recordCacheNow, "", cache)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range []*OutputGuard{guard, full} {
		if _, err := g.Text("SYNTH-123456", "message", false); err != nil {
			t.Fatal(err)
		}
	}
	got, err := writeRecord(CheckpointSchema, value, RecordDefaults, guard, recordCacheNow, "", cache)
	if err != nil {
		t.Fatal(err)
	}
	want, err := WriteRecord(CheckpointSchema, value, RecordDefaults, full, recordCacheNow, "")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first.JSON(), want.JSON()) {
		t.Fatalf("the fixture does not exercise the key: emitting its label changes nothing:\n%s", want.JSON())
	}
	if !bytes.Equal(got.JSON(), want.JSON()) {
		t.Fatalf("the cached pass wrote\n%s\nwhere a full scan writes\n%s", got.JSON(), want.JSON())
	}
}

func recordCacheMembers(n int) *Value {
	dispatches := Array()
	for i := 0; i < n; i++ {
		dispatches.Append(ObjectOf("id", String(fmt.Sprintf("d%d", i)), "result", String(strings.Repeat(fmt.Sprintf("row %d of the result; ", i), 100))))
	}
	return ObjectOf("id", String("run-1"), "durable", ObjectOf("dispatches", dispatches))
}

// The guard work of save n is flat in n: each save scans what it adds, not the whole record.
func TestRecordGuardCacheSaveCostIsFlat(t *testing.T) {
	guard := recordCacheGuard(t)
	cache := &recordGuardCache{}
	scanned := []int{}
	for n := 1; n <= 30; n++ {
		before := cache.scanned
		if _, err := writeRecord(CheckpointSchema, recordCacheMembers(n), RecordDefaults, guard, recordCacheNow, "", cache); err != nil {
			t.Fatal(err)
		}
		scanned = append(scanned, cache.scanned-before)
	}
	whole := len(recordCacheMembers(30).Get("durable").JSON())
	for n := 1; n < len(scanned); n++ {
		if scanned[n] > 2*scanned[0] {
			t.Fatalf("save %d scanned %d bytes where one member is %d (the record holds %d): %v", n+1, scanned[n], scanned[0], whole, scanned)
		}
	}
}

// Any change of guard or policy scans every member again, and the same guard and policy scan nothing.
func TestRecordGuardCacheRescansOnGuardOrPolicyChange(t *testing.T) {
	guard := recordCacheGuard(t)
	cache := &recordGuardCache{}
	value := recordCacheMembers(5)
	scan := func(policy RecordsPolicy, g *OutputGuard) int {
		t.Helper()
		before := cache.scanned
		if _, err := writeRecord(CheckpointSchema, value, policy, g, recordCacheNow, "", cache); err != nil {
			t.Fatal(err)
		}
		return cache.scanned - before
	}
	whole := scan(RecordDefaults, guard)
	if whole == 0 || scan(RecordDefaults, guard) != 0 {
		t.Fatal("an unchanged record is scanned again under the same guard and policy")
	}
	policy := RecordDefaults
	policy.RetainDays = 7
	if got := scan(policy, guard); got != whole {
		t.Fatalf("a policy change scanned %d of %d bytes", got, whole)
	}
	if got := scan(policy, recordCacheGuard(t)); got != whole {
		t.Fatalf("another guard scanned %d of %d bytes", got, whole)
	}
	other := recordCacheGuard(t, OutputPattern{Name: "token", Pattern: "token-[0-9]"})
	if got := scan(policy, other); got != whole {
		t.Fatalf("a guard with other patterns scanned %d of %d bytes", got, whole)
	}
	other.mu.Lock()
	other.Mode = "off"
	other.mu.Unlock()
	if got := scan(policy, other); got != whole {
		t.Fatalf("a guard in another mode scanned %d of %d bytes", got, whole)
	}
}

// A work-bound refusal partway through a pass: the full scan and the cached scan refuse alike, the entries made
// before the refusal are kept, and the next pass over a record without the member that refused agrees with a full
// scan and is served from them.
func TestRecordGuardCacheKeepsTheEntriesMadeBeforeARefusalPartway(t *testing.T) {
	incremental, full := recordCacheGuard(t), recordCacheGuard(t)
	rows := func(bomb string) *Value {
		items := []string{}
		for i, text := range []string{"first", "second", bomb, "third"} {
			result := strings.Repeat("row "+text+" of the result; ", 60)
			if len(text) > 1000 {
				result = text // a member past the guard's work bound
			}
			raw, _ := json.Marshal(map[string]any{"id": fmt.Sprintf("d%d", i), "result": result})
			items = append(items, string(raw))
		}
		return MustParseJSON(`{"id":"run-1","status":"running","text":"start","durable":{"dispatches":[` + strings.Join(items, ",") + `]}}`)
	}
	cache := &recordGuardCache{}
	refusedRecord := rows(strings.Repeat("x", 200000))
	_, errCached := writeRecord(CheckpointSchema, refusedRecord, RecordDefaults, incremental, recordCacheNow, "", cache)
	_, errFull := writeRecord(CheckpointSchema, refusedRecord, RecordDefaults, full, recordCacheNow, "", nil)
	if errCached == nil || errFull == nil || errCached.Error() != errFull.Error() {
		t.Fatalf("the passes did not refuse alike: cached %v, full %v", errCached, errFull)
	}
	if len(cache.entries) == 0 {
		t.Fatal("the entries made before the refusal were dropped")
	}
	if !reflect.DeepEqual(emittedLabelsOf(incremental), emittedLabelsOf(full)) {
		t.Fatal("emitted labels differ after the refusal")
	}
	next := rows("fourth")
	before := cache.scanned
	got, err := writeRecord(CheckpointSchema, next, RecordDefaults, incremental, recordCacheNow, "", cache)
	if err != nil {
		t.Fatal(err)
	}
	want, err := writeRecord(CheckpointSchema, next, RecordDefaults, full, recordCacheNow, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.JSON(), want.JSON()) || !reflect.DeepEqual(emittedLabelsOf(incremental), emittedLabelsOf(full)) {
		t.Fatalf("after the refusal the cached pass wrote\n%s\nwhere a full scan writes\n%s", got.JSON(), want.JSON())
	}
	if scanned := cache.scanned - before; scanned > len(next.JSON())/2 {
		t.Fatalf("the pass after the refusal scanned %d of %d bytes: the entries made before it were not served", scanned, len(next.JSON()))
	}
}
