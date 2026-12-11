package eino_test

// agent#449: a history reader named in leaveOutTools. The cases are those of
// packages/harness/hostPersonaAndOffer.test.ts (the names, the refusal and the guardrail) and of
// go/context/leave_out_readers_test.go (the exemptions and the index text).

import (
	"net/http"
	"slices"
	"testing"

	"github.com/Judgment-Pack/judgment-pack-agent/go/adapter"
	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
)

func TestAReaderNamedInLeaveOutToolsLeavesOnlyThatReaderOutOfTheOfferAndRefusesItsCall(t *testing.T) {
	for _, text := range []bool{false, true} {
		for _, left := range runcontext.HistoryReaders {
			requests, events := conversation(t, func(run *adapter.Run) {
				if text {
					textTools(run)
				}
				run.LeaveOutTools = []string{left}
			}, func(n int, _ asked) *http.Response {
				if n == 1 {
					if text {
						return textCall(left, `{"id":"x"}`)
					}
					return call(left, `{"id":"x"}`)
				}
				return observationReply("Done.", nil)
			})
			if !text {
				for _, name := range runcontext.HistoryReaders {
					if requests[0].tools[name] == (name == left) {
						t.Errorf("%s left out by name: %s offered %v", left, name, requests[0].tools[name])
					}
				}
			}
			want := []string{"tool_call", "guardrail refused: " + runcontext.LeftOutRefusal(left), "tool_result"}
			if got := historySequence(events, left); !slices.Equal(got, want) {
				t.Errorf("text=%v %s: the stream says %q, want %q", text, left, got, want)
			}
		}
	}
}
