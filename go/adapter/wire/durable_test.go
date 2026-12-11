package wire

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Judgment-Pack/judgment-pack-agent/go/failure"
)

func TestDurableModelSharedTerminalEvidence(t *testing.T) {
	raw, err := os.ReadFile("../../../contract/fixtures/storage/model-terminals.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures struct {
		Cases []struct {
			Name     string
			Family   EndpointKind
			Streamed bool
			Body     string
			Accepted bool
		}
	}
	if err = json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	for _, row := range fixtures.Cases {
		t.Run(row.Name, func(t *testing.T) {
			if accepted := verifyDurableTerminal(context.Background(), row.Family, row.Streamed, []byte(row.Body)) == nil; accepted != row.Accepted {
				t.Fatalf("terminal admission=%v expected=%v", accepted, row.Accepted)
			}
			response := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(row.Body))}
			if row.Streamed {
				response.Header.Set("Content-Type", "text/event-stream")
			}
			err := QuarantineDurableResponse(context.Background(), row.Family, response)
			if (err == nil) != row.Accepted {
				t.Fatal("original response quarantine disagrees with terminal evidence")
			}
			if err == nil {
				replayed, _ := io.ReadAll(response.Body)
				if !bytes.Equal(replayed, []byte(row.Body)) {
					t.Fatal("response replay changed bytes")
				}
			}
		})
	}
}
func TestDurableModelQuarantineBoundsAndCancellation(t *testing.T) {
	oversized := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", DurableModelBytes+1)))}
	if QuarantineDurableResponse(context.Background(), OpenAICompatible, oversized) == nil {
		t.Fatal("oversized response accepted")
	}
	reader, writer := io.Pipe()
	defer writer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	response := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: reader}
	done := make(chan error, 1)
	go func() { done <- QuarantineDurableResponse(ctx, OpenAICompatible, response) }()
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled never-ending body accepted")
		}
	case <-time.After(time.Second):
		t.Fatal("root cancellation did not end quarantine")
	}
}

// #455: an answer with an error status is classed by its status whatever its body holds, with its status and the
// provider's retry time, on every family and in a whole or a streamed read; its outcome stays unknown, because an
// empty or unreadable body proves no refusal. A JSON error object keeps being the verified refusal it was, and an
// unreadable 2xx answer stays invalid-response with neither a status nor a retry time. The cases are handwritten
// (contract/fixtures/storage/model-refusals.json) and the TypeScript reads the same file.
func TestDurableModelErrorStatusKeepsItsStatusAndRetryAfter(t *testing.T) {
	raw, err := os.ReadFile("../../../contract/fixtures/storage/model-refusals.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures struct {
		Now   string
		Cases []struct {
			Name        string
			Family      EndpointKind
			Status      int
			ContentType string
			Headers     map[string]string
			Body        string
			Kind        string
			Failure     struct {
				Code    string
				Outcome string
				Status  *int64
				RetryAt *string
			}
		}
	}
	if err = json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	now, err := time.Parse(time.RFC3339Nano, fixtures.Now)
	if err != nil || len(fixtures.Cases) == 0 {
		t.Fatalf("the fixture has no clock or no cases: %v", err)
	}
	for _, row := range fixtures.Cases {
		t.Run(row.Name, func(t *testing.T) {
			header := http.Header{}
			if row.ContentType != "" {
				header.Set("Content-Type", row.ContentType)
			}
			for name, value := range row.Headers {
				header.Set(name, value)
			}
			response := &http.Response{StatusCode: row.Status, Header: header, Body: io.NopCloser(strings.NewReader(row.Body))}
			got := quarantineDurableResponse(context.Background(), row.Family, response, now)
			if got == nil {
				t.Fatal("an answer with nothing to verify was accepted")
			}
			_, refusal := got.(*RelayRefusal)
			if refusal != (row.Kind == "refusal") {
				t.Fatalf("read as a refusal: %v, the fixture says %q (%v)", refusal, row.Kind, got)
			}
			f := failure.Normalize(got, "model", now)
			if f.Code != row.Failure.Code || f.Outcome != row.Failure.Outcome || f.Source != "model" {
				t.Fatalf("the failure is %s %s %s, want %s %s", f.Source, f.Code, f.Outcome, row.Failure.Code, row.Failure.Outcome)
			}
			if (f.Status == nil) != (row.Failure.Status == nil) || f.Status != nil && *f.Status != *row.Failure.Status {
				t.Fatalf("the status is %v, want %v", f.Status, row.Failure.Status)
			}
			if (f.RetryAt == nil) != (row.Failure.RetryAt == nil) || f.RetryAt != nil && *f.RetryAt != *row.Failure.RetryAt {
				t.Fatalf("the retry time is %v, want %v", f.RetryAt, row.Failure.RetryAt)
			}
			if row.Kind == "refusal" {
				replayed, _ := io.ReadAll(response.Body)
				if string(replayed) != row.Body {
					t.Fatal("a verified refusal's bytes were changed")
				}
			}
		})
	}
}

// A response with no body at all, an oversized error body and one that is not UTF-8 keep their status as well; a
// 2xx answer with none of them verifies nothing.
func TestDurableModelErrorStatusWithNoReadableBody(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		status int
		body   io.ReadCloser
		code   string
	}{
		{"no body", 429, nil, "rate-limited"},
		{"oversized", 503, io.NopCloser(strings.NewReader(strings.Repeat("x", DurableModelBytes+1))), "unavailable"},
		{"not UTF-8", 404, io.NopCloser(strings.NewReader("\xff\xfe")), "invalid-request"},
		{"a 2xx with no body", 200, nil, "invalid-response"},
		{"an oversized 2xx", 200, io.NopCloser(strings.NewReader(strings.Repeat("x", DurableModelBytes+1))), "invalid-response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := &http.Response{StatusCode: tc.status, Header: http.Header{"Retry-After": []string{"60"}}, Body: tc.body}
			f := failure.Normalize(quarantineDurableResponse(context.Background(), OpenAICompatible, response, now), "model", now)
			if f.Code != tc.code || f.Outcome != "unknown" {
				t.Fatalf("the failure is %s %s, want %s unknown", f.Code, f.Outcome, tc.code)
			}
			if tc.code == "invalid-response" {
				if f.Status != nil || f.RetryAt != nil {
					t.Fatalf("an unreadable 2xx answer carries %v %v", f.Status, f.RetryAt)
				}
				return
			}
			if f.Status == nil || *f.Status != int64(tc.status) || f.RetryAt == nil || *f.RetryAt != "2030-01-01T00:01:00.000Z" {
				t.Fatalf("the status and retry time are %v %v", f.Status, f.RetryAt)
			}
		})
	}
	if QuarantineDurableResponse(context.Background(), OpenAICompatible, nil) == nil {
		t.Fatal("no response at all was accepted")
	}
}

// An answer whose status is no error status (1xx, 3xx, 600 and up) has no status to keep: with no body, an HTML body
// or a JSON body that is no object it stays invalid-response, with neither a status nor a retry time (#455).
func TestDurableModelStatusesThatAreNoErrorStatusStayInvalidResponse(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, status := range []int{100, 101, 199, 300, 302, 304, 399, 600, 999} {
		for name, body := range map[string]io.ReadCloser{
			"no body":   nil,
			"empty":     io.NopCloser(strings.NewReader("")),
			"HTML":      io.NopCloser(strings.NewReader("<html>moved</html>")),
			"not UTF-8": io.NopCloser(strings.NewReader("\xff\xfe")),
		} {
			t.Run(strings.Join([]string{http.StatusText(status), name}, " "), func(t *testing.T) {
				response := &http.Response{StatusCode: status, Header: http.Header{"Retry-After": []string{"60"}, "Location": []string{"/elsewhere"}}, Body: body}
				f := failure.Normalize(quarantineDurableResponse(context.Background(), OpenAICompatible, response, now), "model", now)
				if f.Code != "invalid-response" || f.Outcome != "unknown" || f.Source != "model" || f.Status != nil || f.RetryAt != nil {
					t.Fatalf("status %d: the failure is %+v, want invalid-response unknown with no status and no retry time", status, f)
				}
			})
		}
	}
}
