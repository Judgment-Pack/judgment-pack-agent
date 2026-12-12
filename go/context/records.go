package runcontext

// ADR records (#101): self-describing records, host-supplied exports, and expiry refusal. The
// package deliberately owns no record store; callers hand ExportRecords every record to export.

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
)

const (
	CheckpointSchema = "https://github.com/Judgment-Pack/judgment-pack-agent/blob/main/contract/schemas/checkpoint.json"
	ProvenanceSchema = "https://github.com/Judgment-Pack/judgment-pack-agent/blob/main/contract/schemas/provenance.json"
	CritiqueSchema   = "https://github.com/Judgment-Pack/judgment-pack-agent/blob/main/contract/schemas/run-event.json#/$defs/critique"
	ExportSchema     = "https://github.com/Judgment-Pack/judgment-pack-agent/blob/main/contract/schemas/export.json"
)

type RecordsPolicy struct {
	RetainDays    int
	RedactOnStore bool
	ExportFormat  string
}

var RecordDefaults = RecordsPolicy{RetainDays: 90, RedactOnStore: true, ExportFormat: "json"}
var recordDigestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

type RecordMarker struct {
	Redactions map[string]int64 `json:"redactions"`
}

type RecordGuard interface {
	JSON(raw json.RawMessage, where string, record bool, markers ...*RecordMarker) (json.RawMessage, error)
}

func ReadRecordsPolicy(members PolicyMembers) (RecordsPolicy, error) {
	out := RecordDefaults
	if held, ok := members["records.retainDays"].Value.(float64); ok {
		out.RetainDays = int(held)
	} else if held, ok := members["records.retainDays"].Value.(int); ok {
		out.RetainDays = held
	}
	if held, ok := members["records.redactOnStore"].Value.(bool); ok {
		out.RedactOnStore = held
	}
	if held, ok := members["records.exportFormat"].Value.(string); ok {
		out.ExportFormat = held
	}
	if out.RetainDays < 1 || out.RetainDays > 36500 || out.ExportFormat != "json" {
		return RecordsPolicy{}, errors.New("invalid records policy")
	}
	return out, nil
}

func recordWithoutDigest(value *Value) *Value {
	out := Object()
	for _, key := range value.Keys() {
		if key != "digest" {
			out.Set(key, value.Get(key).Clone())
		}
	}
	return out
}

func RecordDigest(value *Value) string {
	return "sha256:" + ContextDigest(CanonicalJSON(recordWithoutDigest(value)))
}

func RecordRetainUntil(policy RecordsPolicy, now time.Time) string {
	return now.UTC().Add(time.Duration(policy.RetainDays) * 24 * time.Hour).Format("2006-01-02T15:04:05.000Z")
}

// recordTextPaths names only model-derived members. Each member gets its own work budget.
var recordTextPaths = []string{
	"durable.dispatches.*.repeatResultJson", "durable.dispatches.*.request", "durable.dispatches.*.result", "durable.dispatches.*.hookResult.result", "durable.children.*.checkpoint", "handoff.answer", "handoff.continuation",
	"text", "explanation", "reason", "plan.*.step", "plan.*.detail",
	"operations.*.name", "operations.*.args", "approval.name", "approval.tool", "approval.args", "approval.request",
	"memories.proposed.*.text", "compaction.summaries.*.summary",
	"context.entries.*.value.@assistant.content.@text.text",
	"context.entries.*.value.@assistant.content.@call.toolName", "context.entries.*.value.@assistant.content.@call.input",
	"context.entries.*.value.@assistant.@answer", "context.entries.@draft.value.text", "context.entries.@draft.value.unknowns",
}

func guardRecord(out *Value, guard RecordGuard, figures *RecordMarker, cache *recordGuardCache) error {
	var scan func(*Value, []string) error
	scan = func(node *Value, path []string) error {
		if node == nil || len(path) == 0 {
			return nil
		}
		key := path[0]
		if key == "*" {
			for _, item := range node.Items() {
				if err := scan(item, path[1:]); err != nil {
					return err
				}
			}
			return nil
		}
		if strings.HasPrefix(key, "@") && key != "@answer" {
			for _, item := range node.Items() {
				matches := key == "@draft" && strings.HasPrefix(editString(item.Get("label")), "draft:") || key == "@assistant" && editString(item.Get("role")) == "assistant" || key == "@text" && editString(item.Get("type")) == "text" || key == "@call" && editString(item.Get("type")) == "tool-call"
				if matches {
					if err := scan(item, path[1:]); err != nil {
						return err
					}
				}
			}
			return nil
		}
		if key == "@answer" {
			key = "content"
			if !node.Get(key).IsString() {
				return nil
			}
		}
		value := node.Get(key)
		if value == nil {
			return nil
		}
		if len(path) > 1 {
			return scan(value, path[1:])
		}
		if names, ok := guard.(interface{ DeclaredName(string) bool }); ok && (key == "name" || key == "tool" || key == "toolName") && names.DeclaredName(value.Str()) {
			return nil
		}
		clean, err := cache.member(guard, value.JSON(), figures)
		if err != nil {
			return err
		}
		parsed, err := ParseJSON(clean)
		if err != nil {
			return err
		}
		node.Set(key, parsed)
		return nil
	}
	for _, path := range recordTextPaths {
		if err := scan(out, strings.Split(path, ".")); err != nil {
			return err
		}
	}
	return nil
}

// guardRecordMember is the storage pass over one selected member (ADR-0018): the guard's marked call on
// the member's JSON text, its redactions counted in figures. Every caller that must agree with what the
// pass leaves in a record calls this.
func guardRecordMember(guard RecordGuard, raw json.RawMessage, figures *RecordMarker) (json.RawMessage, error) {
	return guard.JSON(raw, "message", true, figures)
}

// recordedForm is what the storage pass leaves of one member's JSON text, its figures discarded (#343):
// raw itself, the same bytes, where redaction on store is off, there is no guard or nothing matched, and
// changed reports whether it differs. A guard refusal (refuse mode, work-bound) is returned, never raw.
func recordedForm(policy RecordsPolicy, guard RecordGuard, raw json.RawMessage) (clean json.RawMessage, changed bool, err error) {
	if !policy.RedactOnStore || guard == nil {
		return raw, false, nil
	}
	clean, err = guardRecordMember(guard, raw, &RecordMarker{Redactions: map[string]int64{}})
	if err != nil {
		return nil, false, err
	}
	return clean, !bytes.Equal(clean, raw), nil
}

func WriteRecord(schema string, value *Value, policy RecordsPolicy, guard RecordGuard, now time.Time, keep string) (*Value, error) {
	return writeRecord(schema, value, policy, guard, now, keep, nil)
}

// writeRecord is WriteRecord for a writer that saves the same record again and again (#415): the storage pass
// takes what cache holds of members it scanned before (record_guard_cache.go). A nil cache scans every member.
func writeRecord(schema string, value *Value, policy RecordsPolicy, guard RecordGuard, now time.Time, keep string, cache *recordGuardCache) (*Value, error) {
	out := value.Clone()
	version := 1
	if schema == CheckpointSchema {
		version = contract.CheckpointVersion
		kept := out.Get("approval").Has("request")
		if out.Has("principal") && kept {
			version = 6
		} else if out.Has("principal") {
			version = 4
		} else if kept {
			version = 5
		} else if hookResultRecordFields(out) {
			// ADR-0033: a durable row holding a host hook's replacement, a member only the current schemas name.
			version = 7
		} else if out.Get("version") != nil && (out.Get("version").Num() == 3 || out.Get("version").Num() == 7) || out.Has("repeatTools") || out.Has("turnRoute") || out.Has("usageBudget") || out.Get("approval").Has("runtime") || taskRecordFields(out) || nativePlanRecordFields(out) {
			version = 3
		}
	}
	out.Set("schema", String(schema)).Set("version", Number(float64(version)))
	if keep == "" {
		keep = RecordRetainUntil(policy, now)
	}
	out.Set("retainUntil", String(keep))
	figures := &RecordMarker{Redactions: map[string]int64{}}
	if policy.RedactOnStore && guard != nil {
		var pass *recordGuardCache
		if cache.begin(guard, policy) {
			pass = cache
		}
		err := guardRecord(out, guard, figures, pass)
		if pass != nil {
			pass.end(err == nil)
		}
		if err != nil {
			return nil, err
		}
	}
	figuresRaw, _ := json.Marshal(figures)
	figuresValue, _ := ParseJSON(figuresRaw)
	out.Set("records", figuresValue)
	out.Set("digest", String(RecordDigest(out)))
	return out, nil
}

func WriteCritique(critique *contract.RunEventCritique, policy RecordsPolicy, guard RecordGuard, now time.Time) (*contract.RunEventCritique, error) {
	raw, err := json.Marshal(critique)
	if err != nil {
		return nil, err
	}
	value, err := ParseJSON(raw)
	if err != nil {
		return nil, err
	}
	written, err := WriteRecord(CritiqueSchema, value, policy, guard, now, "")
	if err != nil {
		return nil, err
	}
	var out contract.RunEventCritique
	if err := json.Unmarshal(written.JSON(), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func ValidRecord(value *Value) bool {
	// #358: a header member may be missing, so each is read nil-safe and a missing one refuses.
	if !value.IsObject() || !supportedRecordVersion(value) || !recordDigestPattern.MatchString(planText(value.Get("digest"))) || planText(value.Get("digest")) != RecordDigest(value) {
		return false
	}
	schema := planText(value.Get("schema"))
	if schema != CheckpointSchema && schema != ProvenanceSchema && schema != CritiqueSchema {
		return false
	}
	until := planText(value.Get("retainUntil"))
	if len(until) == 0 || U16Length(until) > 40 {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, until)
	return err == nil
}

func ValidRecordHeader(value *Value, schema string) bool {
	// #358: a header member may be missing, so each is read nil-safe and a missing one refuses.
	if !value.IsObject() || planText(value.Get("schema")) != schema || !supportedRecordVersion(value) || !recordDigestPattern.MatchString(planText(value.Get("digest"))) {
		return false
	}
	until := planText(value.Get("retainUntil"))
	if len(until) == 0 || U16Length(until) > 40 {
		return false
	}
	_, err := time.Parse(time.RFC3339Nano, until)
	return err == nil
}

type RecordsExpired struct{}

func (e *RecordsExpired) Error() string       { return "records expired" }
func (e *RecordsExpired) FailureCode() string { return "stale-state" }
func (e *RecordsExpired) Event() contract.RunEvent {
	reason := "records expired"
	return contract.StampEvent(contract.RunEvent{Guardrail: &contract.RunEventGuardrail{Type: "guardrail", Tool: "resume", Action: "refused", Reason: &reason, Detail: "records expired"}})
}

func RefuseExpired(until string, now time.Time) error {
	deadline, err := time.Parse(time.RFC3339Nano, until)
	if err != nil {
		return errSavedExecution
	}
	if !deadline.After(now) {
		return &RecordsExpired{}
	}
	return nil
}

type RecordsExport struct {
	Manifest contract.Export   `json:"manifest"`
	Records  []json.RawMessage `json:"records"`
}

func ExportRecords(records []json.RawMessage, policy RecordsPolicy, packageVersion string, now time.Time) (RecordsExport, string, contract.RunEvent, error) {
	if len(records) > 10000 {
		return RecordsExport{}, "", contract.RunEvent{}, errors.New("too many records")
	}
	entries := make([]contract.ExportRecord, 0, len(records))
	kept := make([]json.RawMessage, 0, len(records))
	for _, raw := range records {
		value, err := ParseJSON(raw)
		if err == nil && planText(value.Get("schema")) == CheckpointSchema {
			if e := contract.CheckRecord("checkpoint", raw); e != nil {
				return RecordsExport{}, "", contract.RunEvent{}, e
			}
		}
		if err != nil || !ValidRecord(value) {
			return RecordsExport{}, "", contract.RunEvent{}, errors.New("the host supplied an invalid record for export")
		}
		entries = append(entries, contract.ExportRecord{Schema: value.Get("schema").Str(), Version: int64(value.Get("version").Num()), Digest: value.Get("digest").Str(), RetainUntil: value.Get("retainUntil").Str(), Bytes: int64(UTF8Bytes(CanonicalJSON(value)))})
		kept = append(kept, append(json.RawMessage(nil), raw...))
	}
	manifest := contract.Export{Schema: ExportSchema, Version: 1, RetainUntil: RecordRetainUntil(policy, now), CreatedAt: now.UTC().Format("2006-01-02T15:04:05.000Z"), PackageVersion: packageVersion, Policy: contract.ExportPolicy{RetainDays: int64(policy.RetainDays), RedactOnStore: policy.RedactOnStore, ExportFormat: policy.ExportFormat}, Records: entries}
	manifestRaw, err := json.Marshal(manifest)
	if err != nil {
		return RecordsExport{}, "", contract.RunEvent{}, err
	}
	manifestValue, _ := ParseJSON(manifestRaw)
	manifest.Digest = RecordDigest(manifestValue)
	out := RecordsExport{Manifest: manifest, Records: kept}
	raw, err := json.Marshal(out)
	if err != nil {
		return RecordsExport{}, "", contract.RunEvent{}, err
	}
	value, err := ParseJSON(raw)
	if err != nil {
		return RecordsExport{}, "", contract.RunEvent{}, err
	}
	text := CanonicalJSON(value)
	digest := "sha256:" + ContextDigest(text)
	event := contract.RunEvent{ExportWritten: &contract.RunEventExportWritten{Type: "export_written", Records: int64(len(records)), Bytes: int64(UTF8Bytes(text)), Digest: digest}}
	return out, text, contract.StampEvent(event), nil
}

func supportedRecordVersion(v *Value) bool {
	n := v.Get("version")
	if n == nil || n.Kind() != KindNumber {
		return false
	}
	return n.Num() == 1 || planText(v.Get("schema")) == CheckpointSchema && n.Num() >= 2 && n.Num() <= 7 && n.Num() == float64(int(n.Num()))
}

// hookResultRecordFields reports a durable row holding a host hook's replacement (ADR-0033): checkpoint 7, where the
// checkpoint carries neither a principal nor a kept approval text (4 to 6 name the member already). A run with no
// such row writes the version it wrote before; one whose last such row goes returns to 3.
func hookResultRecordFields(value *Value) bool {
	for _, row := range value.Get("durable").Get("dispatches").Items() {
		if row.Has("hookResult") {
			return true
		}
	}
	return false
}

func nativePlanRecordFields(value *Value) bool {
	for _, row := range value.Get("durable").Get("dispatches").Items() {
		if row.Has("planPause") {
			return true
		}
	}
	for _, row := range value.Get("planState").Get("decisions").Items() {
		if row.Has("nativeInvocation") {
			return true
		}
	}
	return false
}
