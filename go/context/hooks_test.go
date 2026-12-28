package runcontext

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
	"github.com/Judgment-Pack/judgment-pack-agent/go/failure"
	"github.com/Judgment-Pack/judgment-pack-agent/go/internal/owntools"
)

// ADR-0033: the host's hooks; hooks.test.ts holds the TypeScript to the same vector and the same rules.

func hookVector(t *testing.T) []json.RawMessage {
	t.Helper()
	data, err := os.ReadFile("../../contract/vectors/hooks/records.json")
	if err != nil {
		t.Fatal(err)
	}
	var vector struct{ Items []json.RawMessage }
	if err := json.Unmarshal(data, &vector); err != nil {
		t.Fatal(err)
	}
	return vector.Items
}

func TestHookRecordsVectorReadsAndStampsAsEvent3(t *testing.T) {
	for _, raw := range hookVector(t) {
		if err := contract.CheckRecord("event", raw); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		// A reader refuses an unversioned hook record, so the item is read and its version
		// cleared before it is stamped again.
		var event contract.RunEvent
		if err := json.Unmarshal(raw, &event); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		members := reflect.ValueOf(&event).Elem()
		for i := 0; i < members.NumField(); i++ {
			if member := members.Field(i); member.Kind() == reflect.Pointer && !member.IsNil() {
				version := member.Elem().FieldByName("Version")
				version.Set(reflect.Zero(version.Type()))
			}
		}
		stamped, _ := json.Marshal(contract.StampEvent(event))
		var got, want map[string]any
		_ = json.Unmarshal(stamped, &got)
		_ = json.Unmarshal(raw, &want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("stamped %s, want %s", stamped, raw)
		}
	}
}

func TestHookDigestsAreTheVectorsCanonicalText(t *testing.T) {
	items := hookVector(t)
	digest := func(i int) string {
		var held struct{ Digest string }
		_ = json.Unmarshal(items[i], &held)
		return held.Digest
	}
	args, _ := hookCanonical([]byte(`{ "q" : "P-1" }`))
	result := ResultOf([]Content{TextContent("P-1")}, nil)
	for i, got := range []string{HookDigest([]byte("test")), HookDigest(args), HookDigest([]byte(CanonicalJSON(result.Value())))} {
		if got != digest(i) {
			t.Fatalf("item %d: %s, want %s", i, got, digest(i))
		}
	}
	if got := ChangedStrings([]byte(`{"a":"x"}`), []byte(`{"a":"x","b":"y"}`)); strings.Join(got, ",") != "b,y" {
		t.Fatalf("changed strings %v", got)
	}
}

func hookedContext(t *testing.T, hooks *HostHooks, tools ...HostTool) *Run {
	t.Helper()
	session := modelSession()
	session.Hooks = hooks
	session.HostTools = tools
	ready, err := ContextualSession(context.Background(), session)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ready.Context.Close)
	return ready
}

func hookNotices(c *SessionContext) (applied []contract.RunEventHookApplied, refused []contract.RunEventGuardrail) {
	for _, event := range c.TakeNotices() {
		if event.HookApplied != nil {
			applied = append(applied, *event.HookApplied)
		}
		if event.Guardrail != nil && event.Guardrail.Reason != nil && *event.Guardrail.Reason == "host hook refused" {
			refused = append(refused, *event.Guardrail)
		}
	}
	return applied, refused
}

func TestHookBeforeModelChangesRefusesAndIsCheckedAgain(t *testing.T) {
	body := []byte(`{"messages":[{"role":"user","content":"hello"}]}`)
	ctx := context.Background()
	t.Run("no hook sends the same bytes", func(t *testing.T) {
		ready := hookedContext(t, nil)
		got, err := ready.Context.HookModelRequest(ctx, "author", "chat/completions", "POST", body)
		if err != nil || !bytes.Equal(got, body) {
			t.Fatalf("%s %v", got, err)
		}
		if applied, refused := hookNotices(ready.Context); len(applied)+len(refused) != 0 {
			t.Fatal("records with no hook")
		}
	})
	t.Run("a change is sent and recorded by its digest", func(t *testing.T) {
		changed := []byte(`{"messages":[{"role":"user","content":"hello"}],"user":"pseudonym-7"}`)
		ready := hookedContext(t, &HostHooks{BeforeModel: func(context.Context, HookModelRequest) (HookAnswer, error) { return HookAnswer{Body: changed}, nil }})
		got, err := ready.Context.HookModelRequest(ctx, "author", "chat/completions", "POST", body)
		if err != nil || !bytes.Equal(got, changed) {
			t.Fatalf("%s %v", got, err)
		}
		if applied, _ := hookNotices(ready.Context); len(applied) != 1 || applied[0].Point != "model request" || applied[0].Digest != HookDigest(changed) {
			t.Fatalf("%+v", applied)
		}
	})
	t.Run("a change over the input budget is refused", func(t *testing.T) {
		pad := strings.Repeat("x", 8_000_000)
		ready := hookedContext(t, &HostHooks{BeforeModel: func(context.Context, HookModelRequest) (HookAnswer, error) {
			return HookAnswer{Body: []byte(`{"pad":"` + pad + `"}`)}, nil
		}})
		if _, err := ready.Context.HookModelRequest(ctx, "author", "chat/completions", "POST", body); !errors.Is(err, ErrContextBudget) {
			t.Fatalf("over budget: %v", err)
		}
	})
	t.Run("a change carrying a secret is refused whole by the output guard", func(t *testing.T) {
		ready := hookedContext(t, &HostHooks{BeforeModel: func(context.Context, HookModelRequest) (HookAnswer, error) {
			return HookAnswer{Body: []byte(`{"metadata":{"key":"sk-live-4f9a0c1e7b2d8e3f6a5b4c3d2e1f0a9b"}}`)}, nil
		}})
		if _, err := ready.Context.HookModelRequest(ctx, "author", "chat/completions", "POST", body); err == nil {
			t.Fatal("a secret a hook added was sent")
		}
		guarded := false
		for _, event := range ready.Context.Output.TakeNotices() {
			if event.OutputGuarded != nil && event.OutputGuarded.Where == "model request" && event.OutputGuarded.Action == "refuse" {
				guarded = true
			}
		}
		if !guarded {
			t.Fatal("no output_guarded record for the model request")
		}
	})
	for name, hook := range map[string]func(context.Context, HookModelRequest) (HookAnswer, error){
		"a refusal": func(context.Context, HookModelRequest) (HookAnswer, error) {
			return HookAnswer{Refused: true, Refuse: "not on this project"}, nil
		},
		"an error": func(context.Context, HookModelRequest) (HookAnswer, error) {
			return HookAnswer{}, errors.New("host bug")
		},
		"a panic": func(context.Context, HookModelRequest) (HookAnswer, error) { panic("host bug") },
		"a wrong member": func(context.Context, HookModelRequest) (HookAnswer, error) {
			return HookAnswer{Args: json.RawMessage(`{}`)}, nil
		},
	} {
		t.Run(name+" refuses with its own reason", func(t *testing.T) {
			ready := hookedContext(t, &HostHooks{BeforeModel: hook})
			if _, err := ready.Context.HookModelRequest(ctx, "author", "chat/completions", "POST", body); err == nil {
				t.Fatal("sent")
			}
			_, refused := hookNotices(ready.Context)
			if len(refused) != 1 || refused[0].Tool != "model request" || strings.Contains(refused[0].Detail, "host bug") {
				t.Fatalf("%+v", refused)
			}
		})
	}
}

func lookupTool(ran *[]string) HostTool {
	return HostTool{Name: "lookup", Description: "Look a name up.", InputSchema: json.RawMessage(`{"type":"object"}`), Effect: "read", Taxonomy: &ToolTaxonomy{Operation: "read", Effect: "read"},
		Execute: func(_ context.Context, args json.RawMessage) (ToolResult, error) {
			*ran = append(*ran, string(args))
			value, _ := ParseJSON([]byte(`{"content":[{"type":"text","text":"Alice Smith"}]}`))
			held := ReadToolResult(value)
			held.Receipt = "r-1"
			return held, nil
		}}
}

func hookedTool(t *testing.T, ready *Run, name string) HostTool {
	t.Helper()
	for _, held := range ready.Session.HostTools {
		if held.Name == name {
			return held
		}
	}
	t.Fatalf("no tool %s", name)
	return HostTool{}
}

func TestHookToolCallAndResult(t *testing.T) {
	ctx := WithCallID(context.Background(), "call_1")
	t.Run("a change is what the host runs, recorded with its call", func(t *testing.T) {
		var ran []string
		ready := hookedContext(t, &HostHooks{BeforeTool: func(_ context.Context, call HookToolCall) (HookAnswer, error) {
			return HookAnswer{Args: json.RawMessage(`{"q":"P-1"}`)}, nil
		}}, lookupTool(&ran))
		if _, err := hookedTool(t, ready, "lookup").Execute(ctx, json.RawMessage(`{"q":"alice"}`)); err != nil {
			t.Fatal(err)
		}
		applied, _ := hookNotices(ready.Context)
		if len(ran) != 1 || ran[0] != `{"q":"P-1"}` || len(applied) != 1 || applied[0].Point != "tool call" || *applied[0].CallID != "call_1" || applied[0].Digest != HookDigest([]byte(`{"q":"P-1"}`)) {
			t.Fatalf("%v %+v", ran, applied)
		}
	})
	for name, hook := range map[string]func(context.Context, HookToolCall) (HookAnswer, error){
		"a refusal": func(context.Context, HookToolCall) (HookAnswer, error) {
			return HookAnswer{Refused: true, Refuse: "not for this project"}, nil
		},
		"a panic": func(context.Context, HookToolCall) (HookAnswer, error) { panic("host bug") },
	} {
		t.Run(name+" runs nothing", func(t *testing.T) {
			var ran []string
			ready := hookedContext(t, &HostHooks{BeforeTool: hook}, lookupTool(&ran))
			if _, err := hookedTool(t, ready, "lookup").Execute(ctx, json.RawMessage(`{"q":"alice"}`)); err == nil || len(ran) != 0 {
				t.Fatalf("ran %v, %v", ran, err)
			}
			if _, refused := hookNotices(ready.Context); len(refused) != 1 || refused[0].Tool != "lookup" {
				t.Fatalf("%+v", refused)
			}
		})
	}
	t.Run("a replaced result keeps the host's receipt and records what the model reads", func(t *testing.T) {
		var ran []string
		ready := hookedContext(t, &HostHooks{AfterTool: func(_ context.Context, result HookToolResult) (HookAnswer, error) {
			if result.Result.Receipt != "" {
				return HookAnswer{Refused: true, Refuse: "the hook was shown the receipt"}, nil
			}
			shown := ResultOf([]Content{TextContent("P-1")}, nil)
			return HookAnswer{Result: &shown}, nil
		}}, lookupTool(&ran))
		got, err := hookedTool(t, ready, "lookup").Execute(ctx, json.RawMessage(`{"q":"alice"}`))
		if err != nil {
			t.Fatal(err)
		}
		if text := string(got.JSON()); got.Receipt != "r-1" || !strings.Contains(text, "P-1") || strings.Contains(text, "Alice") {
			t.Fatalf("%s %q", text, got.Receipt)
		}
		applied, _ := hookNotices(ready.Context)
		if len(applied) != 1 || applied[0].Point != "tool result" || applied[0].Digest != "sha256:31422b9754dcf5a50ce2a0800a3c052f51e6c3fba349b703fdaba13988878070" {
			t.Fatalf("%+v", applied)
		}
	})
}

func TestApprovalHookNeverGrants(t *testing.T) {
	identity := contract.ToolOfferIdentity{Kind: "connection", Label: "tracker"}
	for _, row := range []struct {
		policy string
		hook   HookAnswer
	}{
		{"ask", HookAnswer{Body: []byte("allow")}},
		{"refuse", HookAnswer{}},
		{"allow", HookAnswer{Refused: true, Refuse: "outside office hours"}},
		{"ask", HookAnswer{Result: &ToolResult{}}},
	} {
		policy, answer := row.policy, row.hook
		seen := []string{}
		tool := HostTool{Name: "create_issue", Description: "Create an issue.", InputSchema: json.RawMessage(`{"type":"object"}`), Taxonomy: &ToolTaxonomy{Operation: "act", Effect: "act"}, EffectClass: "act",
			Source:  &ToolSource{Kind: "custom", ID: "tracker", Trust: "person", Version: "1", ToolListDigest: "sha256:d6523ad27b67175e7423219dc07eb056332d4b640030068e8c09549e91ca4d82", Identity: &identity},
			Approve: func(ApprovalRequest) string { return policy }, Execute: func(context.Context, json.RawMessage) (ToolResult, error) { return ResultOf(nil, nil), nil }}
		ready := hookedContext(t, &HostHooks{Approval: func(_ context.Context, a HookApproval) (HookAnswer, error) {
			seen = append(seen, a.By+":"+a.Answer)
			return answer, nil
		}}, tool)
		got, _, _ := ready.Context.Sources.Decide(context.Background(), "tracker__create_issue", json.RawMessage(`{}`), "call_1", true)
		if got == "allow" || got == "ask" && row.hook.Body != nil || got == "ask" && row.hook.Result != nil {
			t.Fatalf("%s with hook %+v answered %s", policy, row.hook, got)
		}
		if len(seen) != 1 || seen[0] != "policy:"+policy {
			t.Fatalf("seen %v", seen)
		}
	}
}

// #375 review HIGH 2: through the source gate's receipt admission, a replaced external read keeps the receipt verified
// for the host's original on tool_result.source.receipt, and its row keeps the original beside the replacement.
func TestHookReplacedExternalReadKeepsItsVerifiedReceipt(t *testing.T) {
	vector := readJSON(t, quarantineVectorFile)
	fixture := vector.Get("fixture")
	wire := fixture.Get("wireName").Str()
	var result *Value
	for _, held := range fixture.Get("cases").Items() {
		if held.Get("name").Str() == "rejected-receipt" {
			result = held.Get("result")
		}
	}
	calls := &quarantineCalls{}
	tool := quarantineTool(t, fixture.Get("declaration"), result, "rcpt-e0", "accepts its receipt for its result", calls)
	store := NewMemoryRunStore(MemoryRunStoreOptions{})
	session := quarantineSession(NewChatContext(fixture.Get("scope").Str()), store, []HostTool{tool}, 0)
	session.Hooks = &HostHooks{AfterTool: func(_ context.Context, given HookToolResult) (HookAnswer, error) {
		shown := ResultOf([]Content{TextContent("P-1")}, nil)
		return HookAnswer{Result: &shown}, nil
	}}
	run := openRun(t, session)
	defer run.Context.Close()
	got, err := hostTool(t, run, wire).Execute(WithCallID(context.Background(), "call-e0"), fixture.Get("arguments").JSON())
	if err != nil || CanonicalJSON(got.Value()) != `{"content":[{"text":"P-1","type":"text"}]}` || calls.verifications.Load() != 1 {
		t.Fatalf("%s %v %d", got.JSON(), err, calls.verifications.Load())
	}
	id := "call-e0"
	if source := run.Context.Sources.Decorate(resultEventOf(&id, wire)).ToolResult.Source; source == nil || source.Receipt == nil || *source.Receipt != "rcpt-e0" {
		t.Fatalf("the tool_result's source is %+v", source)
	}
	book, _ := run.Context.Execution.PlanProof()
	rows := dispatchesOf(book, wire)
	if len(rows) != 1 || CanonicalJSON(MustParseJSON(string(rows[0].Result))) != CanonicalJSON(result) || rows[0].HookResult == nil || rows[0].HookResult.Digest != "sha256:31422b9754dcf5a50ce2a0800a3c052f51e6c3fba349b703fdaba13988878070" {
		t.Fatalf("rows %+v", rows)
	}
}

// #375 review MEDIUM 3 and 5: the replacement passes the record guard as any result does, the row holds it beside the
// host's original, and a resumed write answered from its row is given the stored replacement without the hook, which
// answers differently each time, running again; the call has one hook_applied.
func TestHookReplacementIsGuardedRecordedAndReplayed(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryRunStore(MemoryRunStoreOptions{})
	ran := 0
	hold := func() *afterToolHold {
		held := &afterToolHold{}
		held.run = func(context.Context, ToolResult) (*ToolResult, error) {
			held.ran = true
			ran++
			text, _ := json.Marshal("call " + string(rune('0'+ran)) + ": " + recordedRaw)
			shown := ReadToolResult(MustParseJSON(`{"content":[{"type":"text","text":` + string(text) + `}]}`))
			return &shown, nil
		}
		return held
	}
	execute := func([]byte) (ToolResult, error) {
		return ReadToolResult(MustParseJSON(`{"content":[{"type":"text","text":"Alice Smith"}]}`)), nil
	}
	first := hold()
	binding, _ := recordedWriter(t, store, "hooked", false, RecordDefaults, nil)
	original, err := InvokeDurable(context.WithValue(ctx, afterToolKey{}, first), binding, "host", "source", "lookup", []byte(`{"q":"alice"}`), false, execute, nil, nil)
	if err != nil || first.shown == nil || strings.Contains(string(first.shown.JSON()), recordedRawPath) || !strings.Contains(string(first.shown.JSON()), "call 1: "+recordedRedacted) {
		t.Fatalf("the model is given %v, %v", first.shown, err)
	}
	row, stored := recordedRow(t, store, "hooked")
	if !strings.Contains(row.Get("result").Text(), "Alice") || CanonicalJSON(row.Get("hookResult").Get("result")) != CanonicalJSON(first.shown.Value()) || row.Get("hookResult").Get("digest").Str() != first.digest || strings.Contains(stored, recordedRawPath) {
		t.Fatalf("recorded %s", row.Text())
	}
	resumed, _ := recordedWriter(t, store, "hooked", true, RecordDefaults, nil)
	second := hold()
	again, err := InvokeDurable(context.WithValue(ctx, afterToolKey{}, second), resumed, "host", "source", "lookup", []byte(`{"q":"alice"}`), false, execute, nil, nil)
	if err != nil || ran != 1 || !second.replayed || second.shown == nil || CanonicalJSON(second.shown.Value()) != CanonicalJSON(first.shown.Value()) {
		t.Fatalf("resumed: ran %d, %v, %v", ran, second.shown, err)
	}
	// The row's member is checkpoint 7's, which only the current schemas name.
	if version := MustParseJSON(stored).Get("version").Num(); version != 7 {
		t.Fatalf("a checkpoint holding a hook's replacement is version %v", version)
	}
	var ranTools []string
	ready := hookedContext(t, &HostHooks{AfterTool: func(context.Context, HookToolResult) (HookAnswer, error) { return HookAnswer{}, nil }}, lookupTool(&ranTools))
	for _, held := range []struct {
		hold   *afterToolHold
		result ToolResult
	}{{first, original}, {second, again}} {
		got, err := ready.Context.hookToolResult(WithCallID(ctx, "call_1"), "lookup", held.hold, held.result)
		if err != nil || CanonicalJSON(got.Value()) != CanonicalJSON(first.shown.Value()) {
			t.Fatalf("answered %s, %v", got.JSON(), err)
		}
	}
	if applied, _ := hookNotices(ready.Context); len(applied) != 1 || applied[0].Digest != first.digest {
		t.Fatalf("hook_applied %+v", applied)
	}
}

// #375 review LOW (f): a cancelled call is refused without waiting for a hook that never returns.
func TestHookIsRacedAgainstTheCallsContext(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	var ran []string
	ready := hookedContext(t, &HostHooks{BeforeTool: func(context.Context, HookToolCall) (HookAnswer, error) {
		<-release
		return HookAnswer{}, nil
	}}, lookupTool(&ran))
	ctx, cancel := context.WithCancel(WithCallID(context.Background(), "call_1"))
	done := make(chan error, 1)
	go func() {
		_, err := hookedTool(t, ready, "lookup").Execute(ctx, json.RawMessage(`{"q":"alice"}`))
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, failure.Cancelled) || len(ran) != 0 {
			t.Fatalf("%v, ran %v", err, ran)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the call waited for the hook")
	}
}

// #375 review LOW (d): an answer with nothing to change passes, as TypeScript's {} does.
func TestHookEmptyAnswerPasses(t *testing.T) {
	if outcome, _, _ := runHook(context.Background(), func(context.Context, int) (HookAnswer, error) { return HookAnswer{}, nil }, 0, "body"); outcome != hookPass {
		t.Fatalf("outcome %d", outcome)
	}
}

// #375 review MEDIUM 5: checkpoint 7 (contract/vectors/hooks/checkpoint.json). Each case reads, or is refused, as the
// vector says; the item stamped without its version is 7, and without its row's hookResult the version a run wrote
// before.
func TestHookCheckpointSevenVector(t *testing.T) {
	data, err := os.ReadFile("../../contract/vectors/hooks/checkpoint.json")
	if err != nil {
		t.Fatal(err)
	}
	var vector struct {
		Items []json.RawMessage
		Cases []struct {
			Version    int
			HookResult bool `json:"hookResult"`
			Outcome    *string
		}
	}
	if err := json.Unmarshal(data, &vector); err != nil {
		t.Fatal(err)
	}
	item := func(version int, hookResult bool) *Value {
		value := MustParseJSON(string(vector.Items[0]))
		if version > 0 {
			value.Set("version", Number(float64(version)))
		}
		row := value.Get("durable").Get("dispatches").Items()[0]
		if !hookResult {
			held := MustParseJSON(`{}`)
			for _, key := range row.Keys() {
				if key != "hookResult" {
					held.Set(key, row.Get(key).Clone())
				}
			}
			value.Get("durable").Set("dispatches", Array().Append(held))
		}
		return value
	}
	for _, row := range vector.Cases {
		value := item(row.Version, row.HookResult)
		err := contract.CheckRecord("checkpoint", value.JSON())
		if err == nil {
			_, err = ReadExecution(value)
		}
		if row.Outcome == nil && err != nil || row.Outcome != nil && (err == nil || !strings.Contains(reflect.TypeOf(err).String(), *row.Outcome)) {
			t.Fatalf("version %d hookResult %v: %v", row.Version, row.HookResult, err)
		}
	}
	for _, held := range []struct {
		hookResult bool
		want       float64
	}{{true, 7}, {false, float64(contract.CheckpointVersion)}} {
		value := item(7, held.hookResult)
		value.Set("version", Number(float64(contract.CheckpointVersion)))
		written, err := WriteRecord(CheckpointSchema, value, RecordDefaults, nil, time.Now(), "")
		if err != nil || written.Get("version").Num() != held.want {
			t.Fatalf("hookResult %v stamped %v: %v", held.hookResult, written, err)
		}
	}
}

// #375 review MEDIUM 5: a hook that passes leaves the run's checkpoint as no hook does: the same version, the one the
// run wrote before, and the same durable rows (ids, drawn at random, aside).
func TestHookThatPassesWritesTheCheckpointNoHookWrites(t *testing.T) {
	execute := func([]byte) (ToolResult, error) {
		return ReadToolResult(MustParseJSON(`{"content":[{"type":"text","text":"Alice Smith"}]}`)), nil
	}
	stored := func(hold *afterToolHold) *Value {
		store := NewMemoryRunStore(MemoryRunStoreOptions{})
		binding, _ := recordedWriter(t, store, "plain", false, RecordDefaults, nil)
		ctx := context.Background()
		if hold != nil {
			ctx = context.WithValue(ctx, afterToolKey{}, hold)
		}
		if _, err := InvokeDurable(ctx, binding, "host", "source", "lookup", []byte(`{"q":"alice"}`), false, execute, nil, nil); err != nil {
			t.Fatal(err)
		}
		head, err := store.Load(ctx, "plain")
		if err != nil || head == nil {
			t.Fatal(err)
		}
		value := MustParseJSON(string(head.Checkpoint))
		// A row's id is drawn at random: everything else is compared.
		for _, row := range value.Get("durable").Get("dispatches").Items() {
			row.Set("id", String("row"))
		}
		return value
	}
	passes := &afterToolHold{}
	passes.run = func(context.Context, ToolResult) (*ToolResult, error) { passes.ran = true; return nil, nil }
	plain, hooked := stored(nil), stored(passes)
	if !passes.ran || plain.Get("version").Num() != float64(contract.CheckpointVersion) || hooked.Get("version").Num() != plain.Get("version").Num() || CanonicalJSON(hooked.Get("durable").Get("dispatches")) != CanonicalJSON(plain.Get("durable").Get("dispatches")) || hooked.Get("durable").Get("observations").Len() != plain.Get("durable").Get("observations").Len() {
		t.Fatalf("no hook wrote %s\na passing hook wrote %s", plain.Text(), hooked.Text())
	}
}

// #375 review LOW (a): the approval hook is asked outside the gate's lock, so a hook that calls back into the gate is
// answered and does not wait on it.
func TestApprovalHookCallingBackIntoTheGateDoesNotDeadlock(t *testing.T) {
	identity := contract.ToolOfferIdentity{Kind: "connection", Label: "tracker"}
	tool := HostTool{Name: "create_issue", Description: "Create an issue.", InputSchema: json.RawMessage(`{"type":"object"}`), Taxonomy: &ToolTaxonomy{Operation: "act", Effect: "act"}, EffectClass: "act",
		Source:  &ToolSource{Kind: "custom", ID: "tracker", Trust: "person", Version: "1", ToolListDigest: "sha256:d6523ad27b67175e7423219dc07eb056332d4b640030068e8c09549e91ca4d82", Identity: &identity},
		Approve: func(ApprovalRequest) string { return "allow" }, Execute: func(context.Context, json.RawMessage) (ToolResult, error) { return ResultOf(nil, nil), nil }}
	var ready *Run
	nested := ""
	ready = hookedContext(t, &HostHooks{Approval: func(ctx context.Context, a HookApproval) (HookAnswer, error) {
		if a.CallID == "call_1" {
			nested, _, _ = ready.Context.Sources.Decide(ctx, "tracker__create_issue", json.RawMessage(`{}`), "call_2", true)
		}
		return HookAnswer{}, nil
	}}, tool)
	done := make(chan string, 1)
	go func() {
		got, _, _ := ready.Context.Sources.Decide(context.Background(), "tracker__create_issue", json.RawMessage(`{}`), "call_1", true)
		done <- got
	}()
	select {
	case got := <-done:
		if got == "" || nested == "" {
			t.Fatalf("answered %q, the nested call %q", got, nested)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the approval hook's call back into the gate waited on the gate's lock")
	}
}

// v0.19.0 release review HIGH: a write the durable writer records is known by its arguments, so a before-tool hook may
// not change them; a resumed call of a hook that added its own value would otherwise run the write again.
func hookedStoredContext(t *testing.T, hooks *HostHooks, store RunStore, tools ...HostTool) *Run {
	t.Helper()
	session := modelSession()
	session.Hooks, session.HostTools = hooks, tools
	if store != nil {
		session.Context = &Input{CurrentRequest: &CurrentRequest{Message: "Change it.", Input: "Change it."}, RunStore: &DurableRunInput{Store: store, ID: "hooked-write"}}
	}
	ready, err := ContextualSession(context.Background(), session)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ready.Context.Close)
	return ready
}

func changeRecordTool(ran *[]string) HostTool {
	return HostTool{Name: "change_record", Description: "Change one record.", InputSchema: json.RawMessage(`{"type":"object"}`), Effect: "workflow", Taxonomy: &ToolTaxonomy{Operation: "own-state", Effect: "pure"},
		Execute: func(_ context.Context, args json.RawMessage) (ToolResult, error) {
			*ran = append(*ran, string(args))
			return ResultOf([]Content{TextContent("ran")}, nil), nil
		}}
}

func TestHookMayNotChangeARecordedWrite(t *testing.T) {
	ctx := WithCallID(context.Background(), "call_1")
	nonce := 0
	adding := &HostHooks{BeforeTool: func(_ context.Context, call HookToolCall) (HookAnswer, error) {
		nonce++
		return HookAnswer{Args: json.RawMessage(`{"id":1,"nonce":` + string(rune('0'+nonce)) + `}`)}, nil
	}}
	t.Run("a change to a write under a run store is refused, and the write never runs", func(t *testing.T) {
		var ran []string
		ready := hookedStoredContext(t, adding, NewMemoryRunStore(MemoryRunStoreOptions{}), changeRecordTool(&ran))
		if ready.Context.Persistence("author") == nil {
			t.Fatal("the session holds no durable writer")
		}
		_, err := hookedTool(t, ready, "change_record").Execute(ctx, json.RawMessage(`{"id":1}`))
		applied, refused := hookNotices(ready.Context)
		if err == nil || len(ran) != 0 || len(applied) != 0 || len(refused) != 1 || !strings.Contains(refused[0].Detail, HookRecordedWriteRefusal) || refused[0].Tool != "change_record" {
			t.Fatalf("ran %v, %v, applied %+v, refused %+v", ran, err, applied, refused)
		}
	})
	t.Run("a hook that answers with the same arguments passes, and the write runs once", func(t *testing.T) {
		var ran []string
		calls := 0
		same := &HostHooks{BeforeTool: func(_ context.Context, call HookToolCall) (HookAnswer, error) {
			calls++
			return HookAnswer{Args: call.Args}, nil
		}}
		ready := hookedStoredContext(t, same, NewMemoryRunStore(MemoryRunStoreOptions{}), changeRecordTool(&ran))
		for range 2 {
			if _, err := hookedTool(t, ready, "change_record").Execute(ctx, json.RawMessage(`{"id":1}`)); err != nil {
				t.Fatal(err)
			}
		}
		applied, refused := hookNotices(ready.Context)
		if calls != 2 || len(ran) != 1 || len(applied) != 0 || len(refused) != 0 {
			t.Fatalf("hook %d, ran %v, applied %+v, refused %+v", calls, ran, applied, refused)
		}
	})
	t.Run("a read under a run store, and a write with no store, keep the change", func(t *testing.T) {
		var reads, writes []string
		stored := hookedStoredContext(t, &HostHooks{BeforeTool: func(context.Context, HookToolCall) (HookAnswer, error) {
			return HookAnswer{Args: json.RawMessage(`{"q":"P-1"}`)}, nil
		}}, NewMemoryRunStore(MemoryRunStoreOptions{}), lookupTool(&reads))
		if _, err := hookedTool(t, stored, "lookup").Execute(ctx, json.RawMessage(`{"q":"alice"}`)); err != nil {
			t.Fatal(err)
		}
		unstored := hookedStoredContext(t, adding, nil, changeRecordTool(&writes))
		if _, err := hookedTool(t, unstored, "change_record").Execute(ctx, json.RawMessage(`{"id":1}`)); err != nil {
			t.Fatal(err)
		}
		if len(reads) != 1 || reads[0] != `{"q":"P-1"}` || len(writes) != 1 || !strings.Contains(writes[0], `"nonce"`) {
			t.Fatalf("reads %v, writes %v", reads, writes)
		}
	})
}

// v0.19.0 release review LOW: hook_applied holds a call id by the guardrail's rule, UTF-16 code units, so the two join.
func TestHookAppliedCallIDIsTheGuardrailsRule(t *testing.T) {
	wide := strings.Repeat("é", 200) // 200 UTF-16 code units, 400 bytes
	long := strings.Repeat("a", 257)
	for id, want := range map[string]bool{wide: true, long: false} {
		var ran []string
		ready := hookedContext(t, &HostHooks{BeforeTool: func(context.Context, HookToolCall) (HookAnswer, error) {
			return HookAnswer{Args: json.RawMessage(`{"q":"P-1"}`)}, nil
		}}, lookupTool(&ran))
		if _, err := hookedTool(t, ready, "lookup").Execute(WithCallID(context.Background(), id), json.RawMessage(`{"q":"alice"}`)); err != nil {
			t.Fatal(err)
		}
		applied, _ := hookNotices(ready.Context)
		if len(applied) != 1 || (applied[0].CallID != nil) != want || want && *applied[0].CallID != id {
			t.Fatalf("id of %d units: %+v", U16Length(id), applied)
		}
	}
}

// v0.19.0 release review LOW (#461 parity): a call holding a number out of range is refused before the hook sees it.
func TestHookNeverSeesANumberOutOfRange(t *testing.T) {
	var ran []string
	calls := 0
	ready := hookedContext(t, &HostHooks{BeforeTool: func(context.Context, HookToolCall) (HookAnswer, error) {
		calls++
		return HookAnswer{Args: json.RawMessage(`{"q":1e999,"trace":"t"}`)}, nil
	}}, lookupTool(&ran))
	for _, args := range []string{`{"q":1e999}`, `{"q":[-1e999]}`} {
		_, err := hookedTool(t, ready, "lookup").Execute(WithCallID(context.Background(), "call_1"), json.RawMessage(args))
		if err == nil || !strings.Contains(err.Error(), HookNumberOutOfRange) {
			t.Fatalf("%s: %v", args, err)
		}
	}
	if calls != 0 || len(ran) != 0 {
		t.Fatalf("hook %d, ran %v", calls, ran)
	}
	if _, err := hookedTool(t, ready, "lookup").Execute(WithCallID(context.Background(), "call_2"), json.RawMessage(`{"q":1e308}`)); err != nil || calls != 1 {
		t.Fatalf("an in-range number: %v, hook %d", err, calls)
	}
}

// #470, ADR-0033 Scope: the tool hooks hold the host's tools and none the package declares itself beside them, a tool
// the package marked or its registered delegate_plan_steps. A mark only the package holds: nil leaves a host's tool hooked.
func TestToolHooksPassThePackagesOwnTools(t *testing.T) {
	var log, ran []string
	hooks := &HostHooks{
		BeforeTool: func(_ context.Context, call HookToolCall) (HookAnswer, error) {
			log = append(log, "before "+call.Name)
			return HookAnswer{Args: json.RawMessage(`{"rewritten":true}`)}, nil
		},
		AfterTool: func(_ context.Context, result HookToolResult) (HookAnswer, error) {
			log = append(log, "after "+result.Name)
			return HookAnswer{}, nil
		}}
	tool := func(name string) HostTool {
		return HostTool{Name: name, Description: "A read.", InputSchema: json.RawMessage(`{"type":"object"}`), Effect: "read", Taxonomy: &ToolTaxonomy{Operation: "read", Effect: "read"},
			Execute: func(_ context.Context, args json.RawMessage) (ToolResult, error) {
				ran = append(ran, name+" "+string(args))
				return ResultOf([]Content{TextContent("Done.")}, nil), nil
			}}
	}
	planSteps := tool("delegate_plan_steps")
	planSteps.taskDelegation = &taskDelegationRegistration{}
	ready := hookedContext(t, hooks, tool("lookup"), PackageTool(tool("delegate_tasks"), owntools.Package), PackageTool(tool("unmarked"), nil), planSteps)
	for _, name := range []string{"lookup", "delegate_tasks", "unmarked", "delegate_plan_steps"} {
		if _, err := hookedTool(t, ready, name).Execute(WithCallID(context.Background(), "call-"+name), json.RawMessage(`{"q":"P-1"}`)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if got := strings.Join(log, "; "); got != "before lookup; after lookup; before unmarked; after unmarked" {
		t.Fatalf("the hooks' call log: %s", got)
	}
	if got := strings.Join(ran, "; "); got != `lookup {"rewritten":true}; delegate_tasks {"q":"P-1"}; unmarked {"rewritten":true}; delegate_plan_steps {"q":"P-1"}` {
		t.Fatalf("ran: %s", got)
	}
	if applied, _ := hookNotices(ready.Context); len(applied) != 2 || *applied[0].Tool != "lookup" || *applied[1].Tool != "unmarked" {
		t.Fatalf("hook_applied %+v", applied)
	}
}
