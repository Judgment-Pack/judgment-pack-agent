package runcontext

// agent#449: leaveOutTools carries the history readers by name. packages/harness/context/leaveOutReaders.test.ts
// holds the same cases in the same order; leaveOutTools is a run option outside the contract's schemas, so, as
// for the history family (agent#430), the two engines' tests carry the shared cases.

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Judgment-Pack/judgment-pack-agent/go/failure"
	"github.com/Judgment-Pack/judgment-pack-agent/go/gate"
)

func TestAReaderNamedInLeaveOutToolsIsLeftOutOfTheAuthorsOfferOnly(t *testing.T) {
	for _, reader := range HistoryReaders {
		names, run := offerOf(t, func(s *Session) { s.LeaveOutTools = []string{reader} })
		today, _ := offerOf(t, nil)
		if !slices.Equal(names, today) {
			t.Fatalf("%s: the run no longer holds every tool: %v", reader, names)
		}
		for _, name := range HistoryReaders {
			if got, want := run.Context.HistoryLeftOut(name), name == reader; got != want {
				t.Errorf("%s left out by name: %s is left out %v, want %v", reader, name, got, want)
			}
		}
		if run.Context.HistoryLeftOut("get_notes") || run.Context.HistoryLeftOut("propose_edit") {
			t.Errorf("%s: a tool that is no reader is left out", reader)
		}
		// The exemptions are the family's: the critic, a delegated child, an objective run and a reformatting run.
		for label, exempt := range map[string]func(*SessionContext) func(){
			"critic":       func(c *SessionContext) func() { c.CriticReading = true; return func() { c.CriticReading = false } },
			"child":        func(c *SessionContext) func() { c.admittedChild = true; return func() { c.admittedChild = false } },
			"objective":    func(c *SessionContext) func() { c.objective = "goal"; return func() { c.objective = "" } },
			"reformatting": func(c *SessionContext) func() { c.Reformatting = true; return func() { c.Reformatting = false } },
		} {
			restore := exempt(run.Context)
			for _, name := range HistoryReaders {
				if run.Context.HistoryLeftOut(name) {
					t.Errorf("%s: the %s lost %s", reader, label, name)
				}
			}
			restore()
		}
		if run.Context.RefuseHistory(reader) != LeftOutRefusal(reader) {
			t.Errorf("%s: refused with another reason", reader)
		}
	}
}

func TestNamingTheFamilyWithAReaderIsTheFamily(t *testing.T) {
	_, family := offerOf(t, func(s *Session) { s.LeaveOutTools = []string{FamilyHistory} })
	_, both := offerOf(t, func(s *Session) { s.LeaveOutTools = []string{ReadTool, FamilyHistory, ReadTool} })
	for _, name := range HistoryReaders {
		if !both.Context.HistoryLeftOut(name) || both.Context.HistoryLeftOut(name) != family.Context.HistoryLeftOut(name) {
			t.Errorf("%s: left out %v with the family and a reader, %v with the family", name, both.Context.HistoryLeftOut(name), family.Context.HistoryLeftOut(name))
		}
		if both.Context.IndexNamesReader(name) != family.Context.IndexNamesReader(name) || !both.Context.IndexNamesReader(name) {
			t.Errorf("%s: the family and a reader changed the index text", name)
		}
	}
}

func TestAnUnknownReaderNameStillEndsTheRunBeforeAnyRequest(t *testing.T) {
	for _, names := range [][]string{{"read_windows"}, {"Search"}, {ReadTool, "list_contexts"}, {"read context"}, {ReadTool, ""}} {
		session := modelSession()
		session.AllowConversation = true
		session.LeaveOutTools = names
		if _, err := ContextualSession(context.Background(), session); err == nil || failure.Normalize(err, "context", time.Time{}).Code != "configuration" {
			t.Errorf("%v opened, or failed with %v", names, err)
		}
	}
	left, err := ReadLeaveOutTools(append([]string{FamilyPlan}, HistoryReaders...))
	if err != nil || len(left) != 1+len(HistoryReaders) {
		t.Fatalf("the four readers and a family: %v, %v", left, err)
	}
}

var indexMarkerHex = regexp.MustCompile(`\b[0-9a-f]{32}\b`)

// unmarked is an index text with its run's random marker replaced, so two runs' texts compare byte for byte.
func unmarked(text string) string { return indexMarkerHex.ReplaceAllString(text, "MARKER") }

// olderResultsOf is the olderResults member of an index text's data block.
func olderResultsOf(t *testing.T, text string) string {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, `{"steps"`) {
			return MustParseJSON(line).Get("olderResults").Str()
		}
	}
	t.Fatalf("no data block in %q", text)
	return ""
}

// indexRun opens a second run of a chat that holds one kept result, leaving out names.
func indexRun(t *testing.T, leave ...string) *Run {
	t.Helper()
	vector := readJSON(t, "contract/vectors/chat/chat-retain.json")
	chat := NewChatContext(vector.Get("fixture").Get("scope").Str())
	ran := map[string]int{}
	first := chatRetainRun(t, vector, chat, ran)
	if _, err := hostTool(t, first, "get_notes").Execute(context.Background(), []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	first.Context.Close()
	session := modelSession()
	session.AllowConversation = true
	session.LeaveOutTools = leave
	session.HostTools = chatRetainTools(vector, ran)
	session.Context = &Input{CurrentRequest: &CurrentRequest{Message: "Look.", Input: "Look."}, Chat: chat}
	return openRun(t, session)
}

func TestTheIndexNoticeBuiltFromAllItsReadersIsToday(t *testing.T) {
	if indexNotice(true, true, true) != IndexNotice {
		t.Fatalf("the notice built from every reader is not IndexNotice:\n%s", indexNotice(true, true, true))
	}
	// The whole index, with nothing left out by name, is today's bytes: the notice, then the data block with the
	// unchanged older-results sentence. The family alone and the family with a reader leave it so, and so does
	// read_context, which the text never names.
	today := unmarked(indexRun(t).Context.indexWithin(100000, 100000))
	if !strings.HasPrefix(today, IndexNotice) || olderResultsOf(t, today) != olderResults || !strings.Contains(today, `"tool":"get_notes"`) {
		t.Fatalf("the index with nothing left out is not today's:\n%s", today)
	}
	for _, leave := range [][]string{{FamilyHistory}, {FamilyHistory, ReadTool}, {"read_context"}, {FamilyEdits}} {
		if got := unmarked(indexRun(t, leave...).Context.indexWithin(100000, 100000)); got != today {
			t.Errorf("leaving out %v changed the index:\n%s", leave, got)
		}
	}
}

func TestTheIndexNamesOnlyTheReadersTheAuthorIsOffered(t *testing.T) {
	today := unmarked(indexRun(t).Context.indexWithin(100000, 100000))
	for _, tc := range []struct {
		leave              []string
		read, search, list bool
	}{
		{leave: []string{ReadTool}, read: false, search: true, list: true},
		{leave: []string{SearchTool}, read: true, search: false, list: true},
		{leave: []string{"list_context"}, read: true, search: true, list: false},
		{leave: []string{ReadTool, SearchTool, "list_context"}, read: false, search: false, list: false},
	} {
		got := unmarked(indexRun(t, tc.leave...).Context.indexWithin(100000, 100000))
		want := indexNotice(tc.read, tc.search, tc.list)
		if !strings.HasPrefix(got, want) || got == today {
			t.Errorf("%v: the index starts %q, want %q", tc.leave, got[:min(len(got), len(want))], want)
		}
		if strings.Contains(got, "Read one with read_window") != tc.read || strings.Contains(got, "search finds text") != tc.search || strings.Contains(got, "list_context lists every entry") != tc.list {
			t.Errorf("%v: the index names a reader the author is not offered, or leaves one out:\n%s", tc.leave, got)
		}
		if !tc.read && !strings.Contains(got, "read_window is left out of this run") {
			t.Errorf("%v: the index does not say read_window is left out", tc.leave)
		}
		older := olderResultsOf(t, got)
		if (older == olderResults) != tc.list || (!tc.list && older != olderResultsListLeftOut) {
			t.Errorf("%v: olderResults is %q", tc.leave, older)
		}
	}
	// The critic is offered every reader, so the index text it may be shown is today's.
	run := indexRun(t, ReadTool)
	run.Context.CriticReading = true
	for _, name := range HistoryReaders {
		if !run.Context.IndexNamesReader(name) {
			t.Errorf("the critic's index no longer names %s", name)
		}
	}
	if gate.UnofferedRefusal(LeftOutRefusal(ReadTool)) == "" {
		t.Fatal("no unoffered refusal")
	}
}
