package runcontext

// #275: what a write that reads alike a recorded one is to that record. The published fingerprint does
// not change; the decision is made from the exact text every row records, so a row a published release
// wrote is judged by the same rule. contract/vectors/storage/durable-repeats.json states the cases and
// storage/durableWrites.test.ts holds the TypeScript to the same ones.
// go/adapter/durablewritetests and go/adapter/durablewiretests drive the same pairs through both adapters.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/failure"
)

type durableRepeatCase struct {
	Label    string `json:"label"`
	Recorded string `json:"recorded"`
	Request  string `json:"request"`
	Decision string `json:"decision"`
}

type durableResumeCall struct {
	Call    string `json:"call"`
	Outcome string `json:"outcome"`
	Answer  string `json:"answer"`
}

type durableRepeatVector struct {
	Cases      []durableRepeatCase `json:"cases"`
	GoCases    []durableRepeatCase `json:"goCases"`
	Recordable []struct {
		Text       string `json:"text"`
		Recordable bool   `json:"recordable"`
	} `json:"recordable"`
	Resume map[string][]durableResumeCall `json:"resume"`
	Items  []DurableDispatch              `json:"items"`
}

func readDurableRepeats(t *testing.T) durableRepeatVector {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repositoryRoot(t), "contract", "vectors", "storage", "durable-repeats.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vector durableRepeatVector
	if err = json.Unmarshal(raw, &vector); err != nil {
		t.Fatal(err)
	}
	if len(vector.Cases) == 0 || len(vector.Recordable) == 0 || len(vector.Items) == 0 {
		t.Fatal("the vector is empty")
	}
	return vector
}

// A store with only the RunStore methods: no history recorder, as v0.10.0 wrote under.
type plainRunStore struct{ RunStore }

var durableScope = DurableScope{Execution: "repeats", Role: "author"}

func durableWriter(t *testing.T, store RunStore, id string, resume bool) *RunBinding {
	t.Helper()
	_, binding := writerFixture(t, store, id, resume)
	binding.Scope = DurableScope{Execution: id, Role: "author"}
	return binding
}

// runs records what a write was run with and answers with it.
func runs(ran *[]string) func([]byte) (ToolResult, error) {
	return func(raw []byte) (ToolResult, error) {
		*ran = append(*ran, string(raw))
		return ResultOf([]Content{TextContent("ran " + string(raw))}, nil), nil
	}
}

// Every case's two texts have one fingerprint, the decision is the vector's, and the writer acts on it.
func TestTheDurableRepeatVector(t *testing.T) {
	ctx := context.Background()
	vector := readDurableRepeats(t)
	if len(vector.GoCases) == 0 {
		t.Fatal("the vector has no Go cases")
	}
	for _, item := range append(append([]durableRepeatCase{}, vector.Cases...), vector.GoCases...) {
		t.Run(item.Label, func(t *testing.T) {
			left, err := durableFingerprint("host", durableScope, "source", "write", []byte(item.Recorded))
			if err != nil {
				t.Fatal(err)
			}
			right, err := durableFingerprint("host", durableScope, "source", "write", []byte(item.Request))
			if err != nil || left != right {
				t.Fatalf("the two texts do not read alike: %s %s %v", left, right, err)
			}
			got := map[durableRepeat]string{durableSame: "same", durableDifferent: "different", durableConflict: "conflict"}[compareDurableRequests([]byte(item.Recorded), []byte(item.Request))]
			if got != item.Decision {
				t.Fatalf("decided %s", got)
			}
			// Through the exported path, on a store that records whatever a release once recorded.
			binding := durableWriter(t, plainRunStore{NewMemoryRunStore(MemoryRunStoreOptions{})}, "repeats", false)
			ran := []string{}
			first := runs(&ran)
			write := func(text string) (ToolResult, error) {
				return InvokeDurable(ctx, binding, "host", "source", "write", []byte(text), false, first, nil, nil)
			}
			recorded := item.Recorded
			// What this release cannot record is put in the book the way a published release left it.
			if _, err := readHistoryRequestJSON([]byte(recorded)); err != nil {
				fingerprint, _ := durableFingerprint("host", binding.Scope, "source", "write", []byte(recorded))
				result, _ := json.Marshal(map[string]any{"content": []any{map[string]any{"type": "text", "text": "ran " + recorded}}})
				binding.Writer.book.Dispatches = append(binding.Writer.book.Dispatches, DurableDispatch{ID: "published-row", Scope: binding.Scope, Kind: "host", Source: "source", Tool: "write", Fingerprint: fingerprint, Request: recorded, RequestDigest: durableDigest([]byte(recorded)), State: "result", Read: false, Result: result})
				ran = append(ran, recorded)
			} else if _, err := write(recorded); err != nil {
				t.Fatal(err)
			}
			before := len(binding.Writer.book.Dispatches)
			result, err := write(item.Request)
			switch item.Decision {
			case "same":
				if err != nil || len(ran) != 1 || result.Content[0].Text() != "ran "+recorded {
					t.Fatalf("ran %q, answered %v, %v", ran, result.Content, err)
				}
			case "conflict":
				var conflict *DurableRequestConflict
				if !errors.As(err, &conflict) || len(ran) != 1 || len(binding.Writer.book.Dispatches) != before {
					t.Fatalf("ran %q, %v", ran, err)
				}
			default:
				var unrecordable *DurableRequestUnrecordable
				if _, bad := readHistoryRequestJSON([]byte(item.Request)); bad != nil {
					if !errors.As(err, &unrecordable) || len(ran) != 1 {
						t.Fatalf("ran %q, %v", ran, err)
					}
					return
				}
				if err != nil || len(ran) != 2 || result.Content[0].Text() != "ran "+item.Request {
					t.Fatalf("ran %q, answered %v, %v", ran, result.Content, err)
				}
			}
		})
	}
}

// What the record can hold is the same on a store with a history recorder and on one without: a call it
// cannot hold is refused before anything is claimed, the writer stays well, and the run goes on.
func TestTheDurableRecordableVector(t *testing.T) {
	ctx := context.Background()
	vector := readDurableRepeats(t)
	for _, store := range []struct {
		name string
		make func() RunStore
	}{{"history store", func() RunStore { return NewMemoryRunStore(MemoryRunStoreOptions{}) }}, {"plain store", func() RunStore { return plainRunStore{NewMemoryRunStore(MemoryRunStoreOptions{})} }}} {
		for _, read := range []bool{false, true} {
			for _, item := range vector.Recordable {
				for _, kind := range []string{"host", "runtime"} {
					t.Run(fmt.Sprintf("%s/%s/read=%v/%s", store.name, kind, read, item.Text), func(t *testing.T) {
						binding := durableWriter(t, store.make(), "recordable", false)
						ran := []string{}
						_, err := InvokeDurable(ctx, binding, kind, "source", "write", []byte(item.Text), read, runs(&ran), nil, nil)
						if item.Recordable {
							if err != nil || len(ran) != 1 {
								t.Fatalf("ran %q, %v", ran, err)
							}
							return
						}
						var refused *DurableRequestUnrecordable
						if !errors.As(err, &refused) || len(ran) != 0 || len(binding.Writer.book.Dispatches) != 0 {
							t.Fatalf("ran %q, %v", ran, err)
						}
						// The writer goes on: the next call runs and is recorded.
						if _, err := InvokeDurable(ctx, binding, kind, "source", "write", []byte(`{"next":1}`), read, runs(&ran), nil, nil); err != nil || len(ran) != 1 {
							t.Fatalf("ran %q, %v", ran, err)
						}
					})
				}
			}
		}
	}
}

// Both refusals read as the model reads a mistake in its input, and say nothing ran.
func TestTheDurableRefusalsAreNamed(t *testing.T) {
	if text := (&DurableRequestConflict{}).Error(); !strings.Contains(text, "exactly as your earlier call shows") || !strings.Contains(text, "tell the person") {
		t.Fatalf("the advice is %s", text)
	}
	for name, err := range map[string]error{"DurableRequestConflict": &DurableRequestConflict{}, "DurableRequestUnrecordable": &DurableRequestUnrecordable{}} {
		held := failure.Normalize(err, "tool", time.Now())
		if held.Code != "invalid-tool-input" || held.Source != "tool" || held.Outcome != "not-started" || held.Detail == nil || !strings.HasPrefix(*held.Detail, name+": ") {
			t.Fatalf("%s normalizes to %+v", name, held)
		}
	}
}

// The fingerprint keeps its published form and its parse error: the digests the vector's rows carry, and
// a request that does not read has no fingerprint at all.
func TestTheDurableFingerprintKeepsItsFormAndItsParseError(t *testing.T) {
	for _, row := range readDurableRepeats(t).Items {
		got, err := durableFingerprint(row.Kind, row.Scope, row.Source, row.Tool, []byte(row.Request))
		if err != nil || got != row.Fingerprint {
			t.Fatalf("%s fingerprints as %s, not %s: %v", row.Request, got, row.Fingerprint, err)
		}
	}
	for _, text := range []string{``, `{bad`, `{"q":1} {"q":2}`, `{"q":1} ]`} {
		var refused *ContinuationNotRecoverable
		if got, err := durableFingerprint("host", durableScope, "source", "write", []byte(text)); !errors.As(err, &refused) || got != "" {
			t.Fatalf("%q fingerprints as %q, %v", text, got, err)
		}
	}
}

func readPublishedCheckpoints(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repositoryRoot(t), "contract", "testdata", "durable-writes", "published-checkpoints.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Checkpoints map[string]string `json:"checkpoints"`
	}
	if err = json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Checkpoints
}

// A resume over a checkpoint a published release wrote: it still reads, its rows keep their fingerprints,
// a row is judged by the bytes it recorded, and no write runs a second time. A row under the old
// fingerprint answers only its own write. Then a second resume, over what this release wrote on top.
func TestAResumeOverAPublishedCheckpoint(t *testing.T) {
	ctx := context.Background()
	vector := readDurableRepeats(t)
	checkpoints := readPublishedCheckpoints(t)
	for _, tag := range []string{"v0.12.0", "v0.10.0"} {
		for _, store := range []struct {
			name string
			make func() RunStore
		}{{"history store", func() RunStore { return NewMemoryRunStore(MemoryRunStoreOptions{}) }}, {"plain store", func() RunStore { return plainRunStore{NewMemoryRunStore(MemoryRunStoreOptions{})} }}} {
			t.Run(tag+"/"+store.name, func(t *testing.T) {
				held := store.make()
				raw := []byte(checkpoints[tag])
				value := MustParseJSON(string(raw))
				if !ValidDurable(value.Get("durable")) {
					t.Fatal("the published book does not read")
				}
				if _, err := held.Commit(ctx, RunCommit{RunID: "published-writes", CommitID: "published", Checkpoint: raw, Events: [][]byte{}}); err != nil {
					t.Fatal(err)
				}
				binding := durableWriter(t, held, "published-writes", true)
				for _, row := range binding.Writer.book.Dispatches {
					got, err := durableFingerprint(row.Kind, row.Scope, row.Source, row.Tool, []byte(row.Request))
					if err != nil || got != row.Fingerprint {
						t.Fatalf("%s fingerprints as %s: %v", row.Request, got, err)
					}
				}
				ran := []string{}
				want := []string{}
				for at, call := range vector.Resume[tag] {
					result, err := InvokeDurable(ctx, binding, "host", "source", "write", []byte(call.Call), false, runs(&ran), nil, nil)
					label := fmt.Sprintf("call %d, %s", at+1, call.Call)
					switch call.Outcome {
					case "run":
						want = append(want, call.Call)
						if err != nil || result.Content[0].Text() != call.Answer {
							t.Fatalf("%s: answered %v, %v", label, result.Content, err)
						}
					case "record":
						if err != nil || result.Content[0].Text() != call.Answer {
							t.Fatalf("%s: answered %v, %v", label, result.Content, err)
						}
					case "conflict":
						var refused *DurableRequestConflict
						if !errors.As(err, &refused) {
							t.Fatalf("%s: %v", label, err)
						}
					case "unrecordable":
						var refused *DurableRequestUnrecordable
						if !errors.As(err, &refused) {
							t.Fatalf("%s: %v", label, err)
						}
					case "unknown":
						var refused *HostOutcomeUnknown
						if !errors.As(err, &refused) {
							t.Fatalf("%s: %v", label, err)
						}
					default:
						t.Fatalf("%s: no outcome %q", label, call.Outcome)
					}
					if fmt.Sprint(ran) != fmt.Sprint(want) {
						t.Fatalf("%s: ran %q, want %q", label, ran, want)
					}
				}
				// Resumed again: everything that ran has its record, and nothing runs a second time.
				if len(want) == 0 {
					t.Fatal("nothing ran")
				}
				again := durableWriter(t, held, "published-writes", true)
				if !ValidDurable(MustParseJSON(string(durableBookJSON(t, again.Writer.book)))) {
					t.Fatal("the book this release wrote does not read")
				}
				for _, call := range vector.Resume[tag] {
					if _, err := InvokeDurable(ctx, again, "host", "source", "write", []byte(call.Call), false, runs(&ran), nil, nil); err != nil && (call.Outcome == "record" || call.Outcome == "run") {
						t.Fatalf("%s: %v", call.Call, err)
					}
				}
				if fmt.Sprint(ran) != fmt.Sprint(want) {
					t.Fatalf("a resume ran %q, want %q", ran, want)
				}
			})
		}
	}
}

func durableBookJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// The checkpoint a write that shares a fingerprint leaves: two rows with one fingerprint, each with its own
// request and digest, and the book still reads.
func TestTwoWritesThatReadAlikeKeepTheirOwnRows(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryRunStore(MemoryRunStoreOptions{})
	binding := durableWriter(t, store, "neighbours", false)
	ran := []string{}
	calls := []string{`{"id":9007199254740992}`, `{"id":9007199254740993}`}
	for _, call := range calls {
		if _, err := InvokeDurable(ctx, binding, "host", "source", "write", []byte(call), false, runs(&ran), nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	head, err := store.Load(ctx, "neighbours")
	if err != nil || head == nil {
		t.Fatal(err)
	}
	var saved contract.Checkpoint
	if err = json.Unmarshal(head.Checkpoint, &saved); err != nil {
		t.Fatal(err)
	}
	book := MustParseJSON(string(head.Checkpoint)).Get("durable")
	if !ValidDurable(book) {
		t.Fatal("the book does not read")
	}
	rows := book.Get("dispatches").Items()
	if len(rows) != 2 || rows[0].Get("fingerprint").Str() != rows[1].Get("fingerprint").Str() || rows[0].Get("request").Str() != calls[0] || rows[1].Get("request").Str() != calls[1] || rows[0].Get("requestDigest").Str() == rows[1].Get("requestDigest").Str() {
		t.Fatalf("the rows are %s", book.Get("dispatches").Text())
	}
}

// Bytes that are not UTF-8 decode as a replacement character, so two of them read alike, and neither says
// what the other was.
func TestRawBytesThatAreNotUTF8AreExactOnNeitherSide(t *testing.T) {
	left, right := []byte("{\"q\":\"\xff\"}"), []byte("{\"q\":\"\xfe\"}")
	if got := compareDurableRequests(left, right); got != durableConflict {
		t.Fatalf("decided %v", got)
	}
	if got := compareDurableRequests(left, left); got != durableSame {
		t.Fatalf("the same bytes decided %v", got)
	}
}

// A book is read closed: a row's fingerprint is what its request says, whichever bytes the row holds, so
// a row cannot be made to answer another write by writing another fingerprint on it.
func TestABookWithAForgedFingerprintDoesNotRead(t *testing.T) {
	var checkpoint struct {
		Durable map[string]any `json:"durable"`
	}
	if err := json.Unmarshal([]byte(readPublishedCheckpoints(t)["v0.12.0"]), &checkpoint); err != nil {
		t.Fatal(err)
	}
	read := func() bool {
		raw, err := json.Marshal(checkpoint.Durable)
		if err != nil {
			t.Fatal(err)
		}
		return ValidDurable(MustParseJSON(string(raw)))
	}
	if !read() {
		t.Fatal("the published book does not read")
	}
	rows := checkpoint.Durable["dispatches"].([]any)
	var row map[string]any
	for _, held := range rows {
		if held.(map[string]any)["kind"] == "host" {
			row = held.(map[string]any)
		}
	}
	honest := row["fingerprint"]
	row["fingerprint"] = "sha256:" + strings.Repeat("a", 64)
	if read() {
		t.Fatal("a row with another fingerprint reads")
	}
	row["fingerprint"] = honest
	if !read() {
		t.Fatal("the honest row does not read")
	}
}

// The binding of a call held for approval covers the text the person was shown, in both languages
// (storage/resume.test.ts). A call that keeps no text binds as it always has.
func TestAnApprovalBindingCoversTheKeptText(t *testing.T) {
	text := `{"id":9007199254740993}`
	approval := contract.CheckpointApproval{CallID: "held", Name: "tracker__create_issue", Tool: "create_issue", Source: contract.ToolOfferSourceRecord{Kind: "custom", ID: "tracker", Trust: "person"}, Args: map[string]json.RawMessage{"id": json.RawMessage(`9007199254740992`)}, State: "asked", Request: &text}
	const want = "sha256:54a95b12cb74b5e1d6634512ec56ca79018b17db2ea2c6551ed165f440d19ce2"
	binding, err := ApprovalBindingOf(approval)
	if err != nil || binding.CallDigest != want {
		t.Fatalf("%+v, %v", binding, err)
	}
	approval.Request = nil
	if binding, err = ApprovalBindingOf(approval); err != nil || binding.CallDigest == want {
		t.Fatalf("%+v, %v", binding, err)
	}
}

// Each checkpoint format holds exactly what it says (#275, ADR-0029). TypeScript reads the same cases in
// storage/durableWrites.test.ts.
func TestTheCheckpointFormatsHoldExactlyWhatTheySay(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repositoryRoot(t), "contract", "vectors", "approval", "kept-text-checkpoint.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vector struct {
		Items []map[string]any `json:"items"`
		Cases []struct {
			Version   int  `json:"version"`
			Request   bool `json:"request"`
			Principal bool `json:"principal"`
			Reads     bool `json:"reads"`
		} `json:"cases"`
	}
	if err = json.Unmarshal(raw, &vector); err != nil {
		t.Fatal(err)
	}
	for _, row := range vector.Cases {
		t.Run(fmt.Sprintf("%d/request=%v/principal=%v", row.Version, row.Request, row.Principal), func(t *testing.T) {
			item := map[string]any{}
			for key, value := range vector.Items[1] {
				item[key] = value
			}
			approval := map[string]any{}
			for key, value := range item["approval"].(map[string]any) {
				approval[key] = value
			}
			if !row.Request {
				delete(approval, "request")
			}
			item["approval"], item["version"] = approval, row.Version
			if !row.Principal {
				delete(item, "principal")
			}
			text, err := json.Marshal(item)
			if err != nil {
				t.Fatal(err)
			}
			_, err = ReadExecution(MustParseJSON(string(text)))
			if row.Reads && err != nil {
				t.Fatalf("does not read: %v", err)
			}
			if !row.Reads && err == nil {
				t.Fatal("reads")
			}
		})
	}
}

// The members decide the format, whatever a feature writer stamps, and a run that keeps no text keeps its version.
func TestTheVersionFollowsWhatTheCheckpointHolds(t *testing.T) {
	text := `{"id":9007199254740993}`
	kept := &contract.CheckpointApproval{CallID: "held", Name: "tracker__write", Tool: "write", Args: map[string]json.RawMessage{"id": json.RawMessage(`9007199254740992`)}, State: "asked", Request: &text}
	plain := &contract.CheckpointApproval{CallID: "held", Name: "tracker__write", Tool: "write", Args: map[string]json.RawMessage{"id": json.RawMessage(`7`)}, State: "asked"}
	principal := &contract.RunPrincipal{}
	steps := []struct {
		name  string
		patch CheckpointPatch
		want  int
	}{
		{"a plain approval keeps the version", CheckpointPatch{"Approval": plain}, 2},
		{"a kept text selects 5", CheckpointPatch{"Approval": kept}, 5},
		{"a feature writer's stamp does not lower it", CheckpointPatch{"Version": 3}, 5},
		{"without the text it is the frozen 3", CheckpointPatch{"Approval": plain}, 3},
		{"a principal selects 4", CheckpointPatch{"Principal": principal}, 4},
		{"both select 6", CheckpointPatch{"Approval": kept}, 6},
		{"a feature writer's stamp does not lower that", CheckpointPatch{"Version": 3}, 6},
		{"without the text it is 4", CheckpointPatch{"Approval": plain}, 4},
	}
	state := &Execution{Version: 2}
	for _, step := range steps {
		next, _, err := MutateCheckpoint(state, step.patch)
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if next.Version != step.want {
			t.Fatalf("%s: version %d", step.name, next.Version)
		}
		state = next
	}
	for _, version := range []int{4, 6} {
		if _, _, err := MutateCheckpoint(&Execution{Version: version}, CheckpointPatch{"Status": "running"}); err == nil {
			t.Fatalf("version %d with no principal", version)
		}
	}
}

// A terminal checkpoint of either new format is reported, with its principal exactly where it has one.
func TestAKeptTextsCheckpointIsReported(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repositoryRoot(t), "contract", "vectors", "approval", "kept-text-checkpoint.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vector struct {
		Items []json.RawMessage `json:"items"`
	}
	if err = json.Unmarshal(raw, &vector); err != nil {
		t.Fatal(err)
	}
	for at, want := range []bool{false, true} {
		var checkpoint contract.Checkpoint
		if err = json.Unmarshal(vector.Items[at], &checkpoint); err != nil {
			t.Fatal(err)
		}
		checkpoint.Status = "complete"
		report, err := ProjectRunReport(checkpoint)
		if err != nil {
			t.Fatal(err)
		}
		if report.Get("version").Num() != 3 || report.Get("checkpointVersion").Num() != float64(checkpoint.Version) || report.Has("principal") != want {
			t.Fatalf("%s", report.Text())
		}
		if _, err = ReadRunReport(report); err != nil {
			t.Fatal(err)
		}
		// A principal is exactly where the version holds one.
		other := report.Clone()
		if want {
			other.Set("checkpointVersion", Number(5))
		} else {
			other.Set("checkpointVersion", Number(6))
		}
		if _, err = ReadRunReport(other); err == nil {
			t.Fatalf("a report that does not hold what checkpoint %v holds reads", other.Get("checkpointVersion").Num())
		}
	}
}

// A record's writer stamps what the record holds, and the event that carries it is event 3.
func TestARecordAndAnEventCarryTheirFormat(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repositoryRoot(t), "contract", "vectors", "approval", "kept-text-checkpoint.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vector struct {
		Items []map[string]any `json:"items"`
	}
	if err = json.Unmarshal(raw, &vector); err != nil {
		t.Fatal(err)
	}
	for at, want := range []float64{5, 6} {
		text, _ := json.Marshal(vector.Items[at])
		written, err := WriteRecord(CheckpointSchema, MustParseJSON(string(text)), RecordDefaults, nil, time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC), "")
		if err != nil {
			t.Fatal(err)
		}
		if written.Get("version").Num() != want || !ValidRecord(written) {
			t.Fatalf("%s", written.Text())
		}
		var checkpoint contract.Checkpoint
		if err = json.Unmarshal(text, &checkpoint); err != nil {
			t.Fatal(err)
		}
		event := contract.StampEvent(contract.RunEvent{ExecutionCheckpoint: &contract.RunEventExecutionCheckpoint{Type: "execution_checkpoint", Checkpoint: checkpoint}})
		if event.ExecutionCheckpoint.Version == nil || *event.ExecutionCheckpoint.Version != 3 {
			t.Fatalf("a checkpoint of version %v goes out on event %v", want, event.ExecutionCheckpoint.Version)
		}
	}
	request := `{"id":9007199254740993}`
	event := contract.StampEvent(contract.RunEvent{ApprovalRequested: &contract.RunEventApprovalRequested{Type: "approval_requested", CallID: "held", Request: &request}})
	if event.ApprovalRequested.Version == nil || *event.ApprovalRequested.Version != 3 {
		t.Fatal("a kept text goes out on another event than 3")
	}
}

// The events vector reads, each at event 3, and event 2 does not hold request.
func TestTheKeptTextEventVector(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repositoryRoot(t), "contract", "vectors", "approval", "kept-text-event.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vector struct {
		Items []map[string]any `json:"items"`
	}
	if err = json.Unmarshal(raw, &vector); err != nil {
		t.Fatal(err)
	}
	for _, item := range vector.Items {
		text, _ := json.Marshal(item)
		if err := contract.CheckRecord("event", text); err != nil {
			t.Fatalf("%s: %v", item["type"], err)
		}
	}
	item := vector.Items[0]
	item["version"] = 2
	text, _ := json.Marshal(item)
	if contract.CheckRecord("event", text) == nil {
		t.Fatal("event 2 holds request")
	}
}

// What a call held for approval keeps, and what the approved call then runs with: a kept text byte for
// byte, once it reads back to args, and otherwise args, only where they cannot have changed the call.
func TestApprovedArgumentsAreWhatThePersonWasShown(t *testing.T) {
	approved := func(args string, request *string) (string, bool) {
		var held map[string]json.RawMessage
		if err := json.Unmarshal([]byte(args), &held); err != nil {
			t.Fatal(err)
		}
		text, ok := approvedArguments(contract.CheckpointApproval{Args: held, Request: request})
		return string(text), ok
	}
	replacement := string(rune(0xfffd))
	for _, args := range []string{`{}`, `{"id":7}`, `{"id":-7}`, `{"id":9007199254740991}`, `{"id":-9007199254740991}`, `{"q":"a"}`, `{"q":true}`, `{"q":false}`, `{"a":[1,{"b":"c"}]}`} {
		if got, ok := approved(args, nil); !ok || got != args {
			t.Errorf("%s with no text runs %q, %v", args, got, ok)
		}
		if approvalRequestOf([]byte(args)) != nil {
			t.Errorf("%s keeps a text it does not need", args)
		}
	}
	for _, args := range []string{`{"id":9007199254740992}`, `{"id":-9007199254740992}`, `{"q":0}`, `{"q":0.5}`, `{"q":null}`, `{"q":"` + replacement + `"}`, `{"` + replacement + `":1}`, `{"a":[0]}`, `{"a":{"b":null}}`, `{"ID":1,"id":2}`} {
		if got, ok := approved(args, nil); ok {
			t.Errorf("%s with no text runs %q", args, got)
		}
		if kept := approvalRequestOf([]byte(args)); kept == nil || *kept != args {
			t.Errorf("%s does not keep its text: %v", args, kept)
		}
	}
	// Another spelling of a number is not args', whatever it reads as.
	for _, text := range []string{`{"id":7.0}`, `{"id":7e0}`, `{"id":9007199254740993}`} {
		if kept := approvalRequestOf([]byte(text)); kept == nil || *kept != text {
			t.Errorf("%s does not keep its text: %v", text, kept)
		}
	}
	// Whitespace, member order and a string's escapes are not kept: no reader of values can tell them, and
	// the person is shown args.
	for _, text := range []string{` {"id":7} `, `{ "id" : 7 }`, `{"b":2,"a":1}`, `{"q":"` + string(rune(0x5c)) + `u0041"}`} {
		if kept := approvalRequestOf([]byte(text)); kept != nil {
			t.Errorf("%s keeps its text", text)
		}
	}
	for _, row := range []struct{ args, text string }{{`{"id":7}`, `{ "id" : 7 }`}, {`{"id":9007199254740992}`, `{"id":9007199254740993}`}, {`{"q":1}`, `{"q":1.0}`}, {`{"q":0}`, `{"q":1e-400}`}, {`{"a":1,"b":2}`, `{"b":2,"a":1}`}} {
		text := row.text
		if got, ok := approved(row.args, &text); !ok || got != text {
			t.Errorf("%s beside %s runs %q, %v", row.text, row.args, got, ok)
		}
	}
	for _, row := range []struct{ args, text string }{{`{"id":7}`, `{"id":8}`}, {`{"id":7}`, `{bad`}, {`{"id":7}`, `{"id":7,"more":1}`}} {
		text := row.text
		if got, ok := approved(row.args, &text); ok {
			t.Errorf("%s beside %s runs %q", row.text, row.args, got)
		}
	}
}

// A kept text is model-derived, like args, so the store's guard reads it.
func TestARecordGuardReadsAKeptApprovalText(t *testing.T) {
	text := `{ "p" : "` + recordTestHomePath + `" }`
	raw, err := json.Marshal(map[string]any{"approval": map[string]any{"args": map[string]any{"p": recordTestHomePath}, "request": text}})
	if err != nil {
		t.Fatal(err)
	}
	out := MustParseJSON(string(raw))
	if err = guardRecord(out, recordTestGuard{}, &RecordMarker{}, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.Text(), recordTestHomePath) {
		t.Fatalf("the guard left %s", out.Text())
	}
}

// Asked again from a checkpoint, where args are the parsed form, the person is shown the text that runs.
func TestAnApprovalAskedAgainShowsTheKeptText(t *testing.T) {
	text := `{"id":9007199254740993}`
	approval := contract.CheckpointApproval{CallID: "held", Name: "tracker__write", Tool: "write", Args: map[string]json.RawMessage{"id": json.RawMessage(`9007199254740992`)}, State: "asked", Request: &text}
	if got := string(ApprovalRequested(approval).ApprovalRequested.Args["id"]); got != "9007199254740993" {
		t.Fatalf("the person was shown %s", got)
	}
	approval.Request = nil
	if got := string(ApprovalRequested(approval).ApprovalRequested.Args["id"]); got != "9007199254740992" {
		t.Fatalf("with no text the person was shown %s", got)
	}
}

// Both languages read contract/vectors/approval/kept-text.json. toolSources.test.ts holds TypeScript's column.
func TestTheKeptApprovalTextVector(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repositoryRoot(t), "contract", "vectors", "approval", "kept-text.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vector struct {
		Items []contract.CheckpointApproval `json:"items"`
		Keeps []struct {
			Text  string `json:"text"`
			Keeps bool   `json:"keeps"`
		} `json:"keeps"`
		Approved []struct {
			Label   string  `json:"label"`
			Args    string  `json:"args"`
			Request *string `json:"request"`
			Go      string  `json:"go"`
		} `json:"approved"`
		Shown []struct {
			Label   string  `json:"label"`
			Args    string  `json:"args"`
			Request *string `json:"request"`
			Text    string  `json:"text"`
			Digest  string  `json:"digest"`
			Runs    string  `json:"runs"`
		} `json:"shown"`
		Decisions []struct {
			Label       string  `json:"label"`
			Args        string  `json:"args"`
			Request     *string `json:"request"`
			Approved    bool    `json:"approved"`
			ShownDigest *string `json:"shownDigest"`
			Reads       bool    `json:"reads"`
		} `json:"decisions"`
		Bindings []struct {
			Args       string  `json:"args"`
			Request    *string `json:"request"`
			Canonical  string  `json:"canonical"`
			CallDigest string  `json:"callDigest"`
		} `json:"bindings"`
	}
	if err = json.Unmarshal(raw, &vector); err != nil {
		t.Fatal(err)
	}
	if len(vector.Items) == 0 || len(vector.Keeps) == 0 || len(vector.Approved) == 0 {
		t.Fatal("the vector is empty")
	}
	for _, item := range vector.Items {
		if item.Request == nil {
			t.Fatal("an item keeps no text")
		}
		if _, ok := approvedArguments(item); !ok {
			t.Fatalf("%s does not read back to its args", *item.Request)
		}
	}
	for _, row := range vector.Shown {
		var args map[string]json.RawMessage
		if err = json.Unmarshal([]byte(row.Args), &args); err != nil {
			t.Fatal(err)
		}
		asked := contract.CheckpointApproval{Args: args, Request: row.Request}
		if got := ApprovalShownArguments(asked); got != row.Text {
			t.Errorf("%s: a host renders %s", row.Label, got)
		}
		if got := ApprovalShownDigest(asked); got != row.Digest {
			t.Errorf("%s: a host binds to %s", row.Label, got)
		}
		if row.Runs != "" {
			if got, ok := approvedArguments(asked); !ok || string(got) != row.Runs {
				t.Errorf("%s: shown %s, runs %s, %v", row.Label, row.Text, got, ok)
			}
		}
	}
	if len(vector.Decisions) == 0 {
		t.Fatal("no decisions")
	}
	held, err := os.ReadFile(filepath.Join(repositoryRoot(t), "contract", "vectors", "approval", "kept-text-decision.json"))
	if err != nil {
		t.Fatal(err)
	}
	var kept struct {
		Text, Args string
		Items      []contract.CheckpointApprovalDecision
	}
	if err = json.Unmarshal(held, &kept); err != nil {
		t.Fatal(err)
	}
	var keptArgs map[string]json.RawMessage
	if err = json.Unmarshal([]byte(kept.Args), &keptArgs); err != nil {
		t.Fatal(err)
	}
	for _, item := range kept.Items {
		if err = approvalDecisionHolds(contract.CheckpointApproval{Args: keptArgs, Request: &kept.Text}, item); err != nil || item.ShownDigest == nil {
			t.Errorf("the vector's decision does not hold: %v", err)
		}
	}
	if len(kept.Items) == 0 {
		t.Fatal("no decision in the vector")
	}
	for _, row := range vector.Decisions {
		var args map[string]json.RawMessage
		if err = json.Unmarshal([]byte(row.Args), &args); err != nil {
			t.Fatal(err)
		}
		err := approvalDecisionHolds(contract.CheckpointApproval{Args: args, Request: row.Request}, contract.CheckpointApprovalDecision{Approved: row.Approved, ShownDigest: row.ShownDigest})
		if (err == nil) != row.Reads {
			t.Errorf("%s: %v", row.Label, err)
		}
		if err != nil && !strings.HasPrefix(err.Error(), "ApprovalNotShown: ") {
			t.Errorf("%s: not named: %v", row.Label, err)
		}
	}
	for _, row := range vector.Bindings {
		var args map[string]json.RawMessage
		if err = json.Unmarshal([]byte(row.Args), &args); err != nil {
			t.Fatal(err)
		}
		binding, err := ApprovalBindingOf(contract.CheckpointApproval{CallID: "held", Name: "tracker__create_issue", Tool: "create_issue", Source: contract.ToolOfferSourceRecord{Kind: "custom", ID: "tracker", Trust: "person"}, Args: args, Request: row.Request})
		if err != nil || binding.CallDigest != row.CallDigest {
			t.Errorf("%s binds as %+v, %v", row.Canonical, binding, err)
		}
	}
	for _, row := range vector.Keeps {
		kept := approvalRequestOf([]byte(row.Text))
		if (kept != nil) != row.Keeps || kept != nil && *kept != row.Text {
			t.Errorf("%s keeps %v, want %v", row.Text, kept, row.Keeps)
		}
	}
	for _, row := range vector.Approved {
		var args map[string]json.RawMessage
		if err = json.Unmarshal([]byte(row.Args), &args); err != nil {
			t.Fatal(err)
		}
		text, ok := approvedArguments(contract.CheckpointApproval{Args: args, Request: row.Request})
		if want := row.Go != "refused"; ok != want || want && string(text) != row.Go {
			t.Errorf("%s: runs %q, %v, want %q", row.Label, text, ok, row.Go)
		}
	}
}

// An empty kept text is no text: it does not read (LOW-10).
func TestAnEmptyKeptTextDoesNotRead(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repositoryRoot(t), "contract", "vectors", "approval", "kept-text-checkpoint.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vector struct {
		Items []map[string]any `json:"items"`
	}
	if err = json.Unmarshal(raw, &vector); err != nil {
		t.Fatal(err)
	}
	item := vector.Items[0]
	item["approval"].(map[string]any)["request"] = ""
	text, _ := json.Marshal(item)
	if _, err = ReadExecution(MustParseJSON(string(text))); err == nil {
		t.Fatal("an empty kept text reads")
	}
}

// The records every checkpoint format reaches: its report with repeat tools on, its archive's derived view and its
// corpus view, at each version from 4.
func keptTextCustody(t *testing.T, version int) *Value {
	t.Helper()
	raw, err := os.ReadFile("../../contract/testdata/repeat-tools/records.json")
	if err != nil {
		t.Fatal(err)
	}
	cp := MustParseJSON(string(raw)).Get("custodyCheckpoint").Clone()
	formats, err := os.ReadFile(filepath.Join(repositoryRoot(t), "contract", "vectors", "approval", "kept-text-checkpoint.json"))
	if err != nil {
		t.Fatal(err)
	}
	item := MustParseJSON(string(formats)).Get("items").Items()[1]
	cp.Set("version", Number(float64(version)))
	if CheckpointHoldsRequest(version) {
		cp.Set("approval", item.Get("approval").Clone())
	}
	if CheckpointHoldsPrincipal(version) {
		cp.Set("principal", item.Get("principal").Clone())
	}
	return cp
}

func TestAKeptTextsRunWithRepeatToolsIsReported(t *testing.T) {
	for _, version := range []int{4, 5, 6} {
		value := keptTextCustody(t, version)
		cp, err := ReadExecution(value)
		if err != nil {
			t.Fatalf("version %d: %v", version, err)
		}
		report, err := ProjectRunReport(*cp)
		if err != nil {
			t.Fatalf("version %d: %v", version, err)
		}
		if !report.Has("repeatTools") {
			t.Fatalf("version %d: %s", version, report.Text())
		}
		if _, err = ReadRunReport(report); err != nil {
			t.Fatalf("version %d does not read: %v", version, err)
		}
	}
}

func TestTheCorpusViewReadsEveryCheckpointFormat(t *testing.T) {
	for _, version := range []int{4, 5, 6} {
		document := keptTextCustody(t, version)
		raw := []byte(CanonicalJSON(document))
		view, err := newCorpusCheckpointView(HistoryObjectRef{HistoryBytesDigest(raw), len(raw)}, document)
		if err != nil || view.SourceVersion != version {
			t.Fatalf("version %d: %+v, %v", version, view.SourceVersion, err)
		}
		encoded, err := json.Marshal(view)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = ReadCorpusCheckpointView([]byte(CanonicalJSON(MustParseJSON(string(encoded))))); err != nil {
			t.Fatalf("version %d does not read back: %v", version, err)
		}
	}
}
