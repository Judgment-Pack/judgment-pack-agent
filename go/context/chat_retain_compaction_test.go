package runcontext

// The entry a compaction retains where its span holds an unkept result (agent#448). The cases are
// contract/vectors/chat/chat-retain-compaction.json (context/chatRetainCompaction.test.ts reads the same).

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
)

// compactingRun opens a run of the chat at the vector's window, its tools declared as the vector says
// (only the named ones), and compacts a transcript whose first exchange is a call of tool and its result.
func compactingRun(t *testing.T, vector *Value, chat *ChatContext, declared []string, tool string) *Run {
	t.Helper()
	fixture := vector.Get("fixture")
	session := windowed(int(fixture.Get("window").Num()), chat)
	session.Prompt = "Look."
	session.Context.CurrentRequest = &CurrentRequest{Message: "Look.", Input: "Look."}
	for _, row := range fixture.Get("tools").Items() {
		name := row.Get("name").Str()
		keep := false
		for _, want := range declared {
			keep = keep || want == name
		}
		if !keep {
			continue
		}
		policy := &ToolContextPolicy{}
		if err := json.Unmarshal(row.Get("contextPolicy").JSON(), policy); err != nil {
			t.Fatal(err)
		}
		session.HostTools = append(session.HostTools, HostTool{Name: name, Description: name, Effect: "read",
			Taxonomy: &ToolTaxonomy{Operation: "read", Effect: "read"}, ContextPolicy: policy, InputSchema: json.RawMessage(`{"type":"object"}`)})
	}
	run := openRun(t, session)
	exchange := fixture.Get("exchange")
	messages := []Message{TextMessage("user", fixture.Get("task").Str()),
		toolCall(exchange.Get("callId").Str(), tool, exchange.Get("arguments")),
		toolResult(exchange.Get("callId").Str(), tool, Output{Type: "text", Value: String(fixture.Get("text").Str())})}
	discussion := fixture.Get("discussion")
	for i := 0; i < int(discussion.Get("rounds").Num()); i++ {
		messages = append(messages, TextMessage("assistant", strings.Repeat(discussion.Get("text").Str(), int(discussion.Get("repeat").Num()))), TextMessage("user", "continue"))
	}
	if _, err := run.Context.Messages(messages, "host", noTools()); err != nil {
		t.Fatal(err)
	}
	if run.Context.Compactions() != 1 {
		t.Fatalf("the transcript was compacted %d times, not once", run.Context.Compactions())
	}
	return run
}

// stepsEntryID is the id of the entry the run lists under the vector's label, and whether there is one.
func stepsEntryID(run *Run, label string) (string, bool) {
	for _, row := range run.Context.Ledger.List(0).Get("items").Items() {
		if row.Get("label").Str() == label {
			return row.Get("contextId").Str(), true
		}
	}
	return "", false
}

func chatHoldsSteps(chat *ChatContext) bool {
	for _, id := range chat.EntryIDs() {
		if strings.Contains(id, "completed-steps") {
			return true
		}
	}
	return false
}

func searchFinds(t *testing.T, run *Run, pattern string) bool {
	t.Helper()
	found, err := run.Context.Ledger.Search(MustParseJSON(`{"pattern":` + QuoteJSON(pattern) + `}`))
	if err != nil {
		t.Fatal(err)
	}
	return len(found.Matches) > 0
}

func TestACompactionKeepsAnUnkeptResultsTextOutOfTheChatsLedger(t *testing.T) {
	vector := readJSON(t, "contract/vectors/chat/chat-retain-compaction.json")
	fixture, expect := vector.Get("fixture"), vector.Get("expect").Get("unkeptSpan")
	label, pattern := fixture.Get("entryLabel").Str(), fixture.Get("searchPattern").Str()
	chat := NewChatContext(fixture.Get("scope").Str())
	first := compactingRun(t, vector, chat, []string{"get_notes", "get_account"}, expect.Get("tool").Str())
	id, listed := stepsEntryID(first, label)
	if listed != expect.Get("firstRun").Get("listsEntry").Truth() {
		t.Fatalf("the first run lists its consumed span: %v", listed)
	}
	if got := searchFinds(t, first, pattern); got != expect.Get("firstRun").Get("searchFinds").Truth() {
		t.Errorf("the first run's search of its own consumed span found: %v", got)
	}
	if held, err := first.Context.Ledger.Read(MustParseJSON(`{"id":` + QuoteJSON(id) + `}`)); err != nil || !strings.Contains(held.Text(), pattern) {
		t.Errorf("the first run read its consumed span as %v, %v", held, err)
	}
	if chatHoldsSteps(chat) != expect.Get("chatLedgerHoldsEntry").Truth() {
		t.Errorf("the chat's ledger holds the consumed span: %v", chat.EntryIDs())
	}
	first.Context.Close()

	second := openRun(t, windowed(int(fixture.Get("window").Num()), chat))
	defer second.Context.Close()
	again := expect.Get("secondRun")
	if _, listed := stepsEntryID(second, label); listed != again.Get("listsEntry").Truth() {
		t.Errorf("the second run lists the first run's consumed span: %v", listed)
	}
	if got := searchFinds(t, second, pattern); got != again.Get("searchFinds").Truth() {
		t.Errorf("the second run's search found the result's text: %v", got)
	}
	_, readErr := second.Context.Ledger.Read(MustParseJSON(`{"id":` + QuoteJSON(id) + `}`))
	_, unitsErr := second.Context.Ledger.ReadUnits(MustParseJSON(`{"id":` + QuoteJSON(id) + `}`))
	refused := readErr != nil && strings.Contains(readErr.Error(), unavailable) && unitsErr != nil
	if refused != again.Get("readRefused").Truth() {
		t.Errorf("the second run's read answered %v and its read_window %v", readErr, unitsErr)
	}
}

func TestACompactionWithNoUnkeptResultRetainsTheChatsEntryAsBefore(t *testing.T) {
	vector := readJSON(t, "contract/vectors/chat/chat-retain-compaction.json")
	fixture, expect := vector.Get("fixture"), vector.Get("expect").Get("keptSpan")
	label, pattern := fixture.Get("entryLabel").Str(), fixture.Get("searchPattern").Str()
	chat := NewChatContext(fixture.Get("scope").Str())
	first := compactingRun(t, vector, chat, []string{"get_notes", "get_account"}, expect.Get("tool").Str())
	id, _ := stepsEntryID(first, label)
	first.Context.Close()
	if chatHoldsSteps(chat) != expect.Get("chatLedgerHoldsEntry").Truth() {
		t.Errorf("the chat's ledger holds the consumed span: %v", chat.EntryIDs())
	}
	second := openRun(t, windowed(int(fixture.Get("window").Num()), chat))
	defer second.Context.Close()
	if _, listed := stepsEntryID(second, label); listed != expect.Get("secondRun").Get("listsEntry").Truth() {
		t.Errorf("the second run lists the first run's consumed span: %v", listed)
	}
	if got := searchFinds(t, second, pattern); got != expect.Get("secondRun").Get("searchFinds").Truth() {
		t.Errorf("the second run's search found the result's text: %v", got)
	}
	// The entry's id carries the digest of its text: the same id is the same bytes, declared tool or none.
	alone := compactingRun(t, vector, NewChatContext(fixture.Get("scope").Str()), []string{"get_notes"}, expect.Get("tool").Str())
	defer alone.Context.Close()
	other, _ := stepsEntryID(alone, label)
	if (other == id) != expect.Get("sameEntryIdWithoutTheOtherTool").Truth() || strings.Contains(id, PrivateIDPrefix) {
		t.Errorf("the entry is %s with the other tool declared and %s without it", id, other)
	}
}

func TestACompletedOperationOfAnUnkeptToolIsRetainedForItsRunOnly(t *testing.T) {
	vector := readJSON(t, "contract/vectors/chat/chat-retain-compaction.json")
	fixture, expect := vector.Get("fixture"), vector.Get("expect").Get("operations")
	pattern := fixture.Get("searchPattern").Str()
	for _, tool := range []string{expect.Get("unkeptTool").Str(), expect.Get("keptTool").Str()} {
		chat := NewChatContext(fixture.Get("scope").Str())
		session := windowed(int(fixture.Get("window").Num()), chat)
		session.Prompt = "Look."
		session.Context.CurrentRequest = &CurrentRequest{Message: "Look.", Input: "Look."}
		for _, name := range []string{"get_notes", "get_account"} {
			policy := &ToolContextPolicy{}
			for _, row := range fixture.Get("tools").Items() {
				if row.Get("name").Str() == name {
					if err := json.Unmarshal(row.Get("contextPolicy").JSON(), policy); err != nil {
						t.Fatal(err)
					}
				}
			}
			session.HostTools = append(session.HostTools, HostTool{Name: name, Description: name, Effect: "read",
				Taxonomy: &ToolTaxonomy{Operation: "read", Effect: "read"}, ContextPolicy: policy, InputSchema: json.RawMessage(`{"type":"object"}`)})
		}
		first := openRun(t, session)
		call := fixture.Get("exchange").Get("callId").Str()
		first.Context.Execution.ObserveToolCall(contract.ToolCall{Type: "tool_call", CallID: &call, Name: tool, Args: json.RawMessage(`{"id":"a-7"}`)})
		first.Context.Execution.ObserveToolResult(contract.ToolResult{Type: "tool_result", CallID: &call, Name: tool, Text: fixture.Get("text").Str()})
		if err := first.Context.Execution.RetainProgress(false); err != nil {
			t.Fatal(err)
		}
		if got := searchFinds(t, first, pattern); got != expect.Get("firstRunSearchFinds").Truth() {
			t.Errorf("%s: the first run's search of its own operation found: %v", tool, got)
		}
		held := false
		for _, id := range chat.EntryIDs() {
			held = held || strings.Contains(id, ":operation-")
		}
		if held != expect.Get("chatLedgerHoldsOperationOf").Get(tool).Truth() {
			t.Errorf("%s: the chat's ledger holds its operation: %v", tool, chat.EntryIDs())
		}
		first.Context.Close()
		second := openRun(t, windowed(int(fixture.Get("window").Num()), chat))
		if got := searchFinds(t, second, pattern); got != expect.Get("secondRunSearchFinds").Get(tool).Truth() {
			t.Errorf("%s: the second run's search found the result's text: %v", tool, got)
		}
		second.Context.Close()
	}
}
