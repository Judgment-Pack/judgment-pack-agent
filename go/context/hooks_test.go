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

	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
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
			value, _ := ParseJSON([]byte(`{"content":[{"type":"text","text":"Alice Smith"}],"receipt":"r-1"}`))
			return ReadToolResult(value), nil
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
			if strings.Contains(string(result.Result.JSON()), "receipt") {
				return HookAnswer{Refused: true, Refuse: "the hook was shown the receipt"}, nil
			}
			shown := ResultOf([]Content{TextContent("P-1")}, nil)
			return HookAnswer{Result: &shown}, nil
		}}, lookupTool(&ran))
		got, err := hookedTool(t, ready, "lookup").Execute(ctx, json.RawMessage(`{"q":"alice"}`))
		if err != nil {
			t.Fatal(err)
		}
		if text := string(got.JSON()); !strings.Contains(text, `"receipt":"r-1"`) || !strings.Contains(text, "P-1") || strings.Contains(text, "Alice") {
			t.Fatalf("%s", text)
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
