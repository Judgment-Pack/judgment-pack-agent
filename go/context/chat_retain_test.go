package runcontext

// ToolContextPolicy.ChatRetain (agent#448): a host tool whose results a chat's ledger does not keep.
// contract/vectors/chat/chat-retain.json states the cases (context/chatRetain.test.ts reads the same).

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
)

// chatRetainTools are the vector's tools, each a read declared by the vector's contextPolicy, counting its runs.
func chatRetainTools(vector *Value, ran map[string]int) []HostTool {
	tools := []HostTool{}
	for _, declared := range vector.Get("fixture").Get("tools").Items() {
		name := declared.Get("name").Str()
		policy := &ToolContextPolicy{}
		if err := json.Unmarshal(declared.Get("contextPolicy").JSON(), policy); err != nil {
			panic(err)
		}
		tools = append(tools, HostTool{Name: name, Taxonomy: &ToolTaxonomy{Operation: "read", Effect: "read"}, Effect: "read", ContextPolicy: policy,
			Description: name, InputSchema: json.RawMessage(`{"type":"object"}`),
			Execute: func(_ context.Context, raw json.RawMessage) (ToolResult, error) {
				ran[name]++
				for _, call := range vector.Get("fixture").Get("calls").Items() {
					if call.Get("tool").Str() == name {
						return ResultOf([]Content{TextContent(call.Get("text").Str())}, nil), nil
					}
				}
				return ToolResult{}, nil
			}})
	}
	return tools
}

func chatRetainRun(t *testing.T, vector *Value, chat *ChatContext, ran map[string]int) *Run {
	t.Helper()
	session := modelSession()
	session.HostTools = chatRetainTools(vector, ran)
	session.Context = &Input{CurrentRequest: &CurrentRequest{Message: "Look.", Input: "Look."}, Chat: chat}
	return openRun(t, session)
}

// entryIDs are the ids of the entries a run's ledger lists, by the label each carries.
func listedByLabel(t *testing.T, run *Run) (labels []string, ids map[string]string) {
	t.Helper()
	ids = map[string]string{}
	for _, row := range run.Context.Ledger.List(0).Get("items").Items() {
		label := row.Get("label").Str()
		if strings.HasPrefix(label, "get_") {
			labels = append(labels, label)
			ids[label] = row.Get("contextId").Str()
		}
	}
	return labels, ids
}

func strings2(list *Value) []string {
	out := []string{}
	for _, item := range list.Items() {
		out = append(out, item.Str())
	}
	return out
}

func sameList(a, b []string) bool { return strings.Join(a, "\n") == strings.Join(b, "\n") }

func TestAToolThatDeclaresChatRetainFalseKeepsItsResultsOutOfTheChat(t *testing.T) {
	vector := readJSON(t, "contract/vectors/chat/chat-retain.json")
	expect := vector.Get("expect")
	chat := NewChatContext(vector.Get("fixture").Get("scope").Str())
	ran := map[string]int{}
	first := chatRetainRun(t, vector, chat, ran)
	for _, call := range vector.Get("fixture").Get("calls").Items() {
		if _, err := hostTool(t, first, call.Get("tool").Str()).Execute(context.Background(), json.RawMessage(call.Get("arguments").Text())); err != nil {
			t.Fatal(err)
		}
	}
	// The run that called the tool lists, reads and searches its result as before.
	labels, ids := listedByLabel(t, first)
	if want := strings2(expect.Get("firstRun").Get("entryLabels")); !sameList(labels, want) {
		t.Fatalf("the first run lists %v, the vector says %v", labels, want)
	}
	for _, label := range strings2(expect.Get("firstRun").Get("readable")) {
		held, err := first.Context.Ledger.Read(MustParseJSON(`{"id":` + QuoteJSON(ids[label]) + `}`))
		if err != nil {
			t.Fatalf("the first run could not read its %s result: %v", label, err)
		}
		for _, call := range vector.Get("fixture").Get("calls").Items() {
			if call.Get("tool").Str() == label && !strings.Contains(held.Text(), call.Get("text").Str()) {
				t.Errorf("the first run read %s as %s", label, held.Text())
			}
		}
	}
	if found, err := first.Context.Ledger.Search(MustParseJSON(`{"pattern":"second tier"}`)); err != nil || len(found.Matches) == 0 {
		t.Errorf("the first run's search of its own result found %v, %v", found, err)
	}
	// The chat's ledger holds the two kept results and not the third.
	for _, id := range chat.EntryIDs() {
		if strings.Contains(id, "get_account") {
			t.Errorf("the chat's ledger holds %s", id)
		}
	}
	first.Context.Close()

	second := chatRetainRun(t, vector, chat, ran)
	defer second.Context.Close()
	data := indexData(t, second.Context.Ledger.Chat().Index(Defaults.TurnIndexEntries, Defaults.TurnIndexBytes, testMarker, IndexNoRoomBound))
	tools := []string{}
	for _, row := range data.Get("steps").Items() {
		tools = append(tools, row.Get("tool").Str())
	}
	if want := strings2(expect.Get("secondRun").Get("indexTools")); !sameList(tools, want) {
		t.Errorf("the second run's index lists %v, the vector says %v", tools, want)
	}
	labels, _ = listedByLabel(t, second)
	if want := strings2(expect.Get("secondRun").Get("entryLabels")); !sameList(labels, want) {
		t.Errorf("the second run lists %v, the vector says %v", labels, want)
	}
	for _, label := range strings2(expect.Get("secondRun").Get("refused")) {
		if _, err := second.Context.Ledger.Read(MustParseJSON(`{"id":` + QuoteJSON(ids[label]) + `}`)); err == nil || !strings.Contains(err.Error(), unavailable) {
			t.Errorf("the second run's read of the first run's %s result answered %v", label, err)
		}
		if _, err := second.Context.Ledger.ReadUnits(MustParseJSON(`{"id":` + QuoteJSON(ids[label]) + `}`)); err == nil {
			t.Errorf("the second run's read_window of the first run's %s result was answered", label)
		}
	}
	if found, err := second.Context.Ledger.Search(MustParseJSON(`{"pattern":"second tier"}`)); err != nil || len(found.Matches) != 0 {
		t.Errorf("the second run's search found the first run's private result: %v, %v", found, err)
	}
	before := map[string]int{}
	for name, count := range ran {
		before[name] = count
	}
	for _, call := range vector.Get("fixture").Get("calls").Items() {
		if _, err := hostTool(t, second, call.Get("tool").Str()).Execute(context.Background(), json.RawMessage(call.Get("arguments").Text())); err != nil {
			t.Fatal(err)
		}
	}
	executions := expect.Get("secondRun").Get("executions")
	for _, name := range executions.Keys() {
		if got, want := ran[name]-before[name], int(executions.Get(name).Num()); got != want {
			t.Errorf("the second run executed %s %d times, the vector says %d", name, got, want)
		}
	}
}

// A result over the result limit is shown as a reference to the retained original (Result): the run reads it
// by its id as before, and a later run of the chat does not.
func TestAnOverLimitResultOfAChatRetainFalseToolIsReadableOnlyByItsRun(t *testing.T) {
	vector := readJSON(t, "contract/vectors/chat/chat-retain.json")
	expect := vector.Get("expect")
	chat := NewChatContext(vector.Get("fixture").Get("scope").Str())
	ran := map[string]int{}
	first := chatRetainRun(t, vector, chat, ran)
	big := ResultOf([]Content{TextContent(strings.Repeat("x", first.Context.Policy.ToolResultBytes+1))}, nil)
	ids := map[string]string{}
	for _, name := range append(strings2(expect.Get("firstRun").Get("overLimitReadable")), strings2(expect.Get("secondRun").Get("overLimitRefused"))...) {
		shown, err := first.Context.Result(name, big)
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = shown.StructuredContent.Get("contextId").Str()
		if ids[name] == "" {
			t.Fatalf("the over-limit result of %s was not retained: %s", name, shown.StructuredContent.Text())
		}
		if _, err := first.Context.Ledger.Read(MustParseJSON(`{"id":` + QuoteJSON(ids[name]) + `}`)); err != nil {
			t.Errorf("the first run could not read its over-limit %s result: %v", name, err)
		}
	}
	first.Context.Close()
	second := chatRetainRun(t, vector, chat, ran)
	defer second.Context.Close()
	for _, name := range strings2(expect.Get("secondRun").Get("overLimitReadable")) {
		if _, err := second.Context.Ledger.Read(MustParseJSON(`{"id":` + QuoteJSON(ids[name]) + `}`)); err != nil {
			t.Errorf("the second run could not read the first run's over-limit %s result, which the chat keeps: %v", name, err)
		}
	}
	for _, name := range strings2(expect.Get("secondRun").Get("overLimitRefused")) {
		if _, err := second.Context.Ledger.Read(MustParseJSON(`{"id":` + QuoteJSON(ids[name]) + `}`)); err == nil || !strings.Contains(err.Error(), unavailable) {
			t.Errorf("the second run's read of the first run's over-limit %s result answered %v", name, err)
		}
	}
}

// A runtime tool keeps its fixed policy: it never says ChatRetain, and a wrapper handed a policy that does, for a
// runtime tool, still keeps the result in the chat.
func TestARuntimeToolIsAlwaysKeptInTheChat(t *testing.T) {
	for _, name := range []string{"get_schema", "get_dialect_contract", "get_dialect_schema", "get_dialect_reference", "get_artifact_version_options", "evaluate", "anything_else", ""} {
		if RuntimeToolContextPolicy(name).ChatRetain != nil {
			t.Errorf("the runtime tool %q declares ChatRetain", name)
		}
	}
	chat := NewChatContext("chat-retain-runtime")
	session := modelSession()
	session.Context = &Input{CurrentRequest: &CurrentRequest{Message: "Read.", Input: "Read."}, Chat: chat}
	run := openRun(t, session)
	defer run.Context.Close()
	no := false
	read := run.Context.Execution.WrapRead("get_schema", func(_ context.Context, _ json.RawMessage) (ToolResult, error) {
		return ResultOf([]Content{TextContent("schema")}, nil), nil
	}, &ToolContextPolicy{Immutable: true, ChatRetain: &no}, true, &KeptRead{Runtime: true})
	if _, err := read(context.Background(), json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if len(chat.EntryIDs()) != 1 {
		t.Errorf("the chat holds %v", chat.EntryIDs())
	}
}

// The declaration carries the member, and an absent member stays absent.
func TestTheDeclarationCarriesChatRetain(t *testing.T) {
	no, yes := false, true
	for _, row := range []struct {
		policy *ToolContextPolicy
		want   string
	}{
		{&ToolContextPolicy{Immutable: true}, `{"immutable":true}`},
		{&ToolContextPolicy{ChatRetain: &no}, `{"chatRetain":false}`},
		{&ToolContextPolicy{ChatRetain: &yes}, `{"chatRetain":true}`},
	} {
		declared := HostTool{Name: "t", ContextPolicy: row.policy}.Declaration()
		raw, err := json.Marshal(declared.ContextPolicy)
		if err != nil || string(raw) != row.want {
			t.Errorf("the declaration carries %s, %v, not %s", raw, err, row.want)
		}
	}
	var held contract.ToolOfferHostToolContextPolicy
	if err := json.Unmarshal([]byte(`{"chatRetain":false}`), &held); err != nil || held.ChatRetain == nil || *held.ChatRetain {
		t.Errorf("the schema's member reads as %v, %v", held.ChatRetain, err)
	}
}

// A checkpoint carries the run's private entries, and a run resumed into the same chat holds them as its own again.
func TestAResumedRunKeepsAPrivateEntryPrivate(t *testing.T) {
	vector := readJSON(t, "contract/vectors/chat/chat-retain.json")
	chat := NewChatContext(vector.Get("fixture").Get("scope").Str())
	ran := map[string]int{}
	first := chatRetainRun(t, vector, chat, ran)
	if _, err := hostTool(t, first, "get_account").Execute(context.Background(), json.RawMessage(`{"id":"a-7"}`)); err != nil {
		t.Fatal(err)
	}
	snapshot := first.Context.Ledger.Snapshot()
	if len(snapshot.Entries) != 1 || !strings.Contains(snapshot.Entries[0].ID, ":"+PrivateIDPrefix+"result-get_account-") {
		t.Fatalf("the checkpoint carries %v", snapshot.Entries)
	}
	first.Context.Close()
	resumed := chatRetainRun(t, vector, chat, ran)
	defer resumed.Context.Close()
	if err := resumed.Context.Ledger.Restore(snapshot); err != nil {
		t.Fatal(err)
	}
	if _, err := resumed.Context.Ledger.Read(MustParseJSON(`{"id":` + QuoteJSON(snapshot.Entries[0].ID) + `}`)); err != nil {
		t.Errorf("the resumed run could not read its private entry: %v", err)
	}
	if len(chat.EntryIDs()) != 0 {
		t.Errorf("the chat's ledger holds %v after the restore", chat.EntryIDs())
	}
	resumed.Context.Close()
	later := chatRetainRun(t, vector, chat, ran)
	defer later.Context.Close()
	if _, err := later.Context.Ledger.Read(MustParseJSON(`{"id":` + QuoteJSON(snapshot.Entries[0].ID) + `}`)); err == nil {
		t.Error("a later run read the private entry")
	}
}
