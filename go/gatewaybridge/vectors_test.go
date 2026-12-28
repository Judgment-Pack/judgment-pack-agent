package gatewaybridge

// The shared handwritten vectors (ADR-0034, tests 1 and 2): the requests the helper sends, byte for
// byte, and each front answer with the refusal it gives. The TypeScript helper reads the same files.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const vectors = "../../contract/testdata/gateway-bridge"

type sentVector struct {
	Name      string            `json:"name"`
	Purpose   string            `json:"purpose"`
	Method    string            `json:"method"`
	Arguments json.RawMessage   `json:"arguments"`
	Headers   map[string]string `json:"headers"`
	Body      string            `json:"body"`
}

type requestVectors struct {
	Description     string            `json:"description"`
	Source          json.RawMessage   `json:"source"`
	Placeholders    map[string]string `json:"placeholders"`
	PlatformHeaders []string          `json:"platformHeaders"`
	NeverSent       []string          `json:"neverSent"`
	Pin             struct {
		Platform string   `json:"platform"`
		Tools    []string `json:"tools"`
	} `json:"pin"`
	Sequence  []sentVector `json:"sequence"`
	Delegated struct {
		Description string `json:"description"`
		Credentials struct {
			Authorization string `json:"authorization"`
			Proof         string `json:"proof"`
			Chain         string `json:"chain"`
		} `json:"credentials"`
		Arguments json.RawMessage   `json:"arguments"`
		Headers   map[string]string `json:"headers"`
		Body      string            `json:"body"`
	} `json:"delegated"`
}

type answerCase struct {
	Name        string            `json:"name"`
	Request     string            `json:"request"`
	Status      int               `json:"status"`
	ContentType *string           `json:"contentType"`
	Headers     map[string]string `json:"headers"`
	Tools       []string          `json:"tools"`
	Body        *string           `json:"body"`
	BodyParts   []json.RawMessage `json:"bodyParts"`
	Code        *string           `json:"code"`
	Outcome     string            `json:"outcome"`
	FrontCode   string            `json:"frontCode"`
	Sent        int               `json:"sent"`
}

func readVector(t *testing.T, name string, into any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(vectors, name))
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

var placeholder = regexp.MustCompile(`\{[a-zA-Z]+\}`)

func substitute(text string, values map[string]string) string {
	return placeholder.ReplaceAllStringFunc(text, func(key string) string {
		if value, ok := values[key]; ok {
			return value
		}
		return key
	})
}

// compareSent holds one request the front read to a vector: its method, path and body byte for
// byte, each header the vector names, nothing past those and the platform's own, none of the never
// sent ones, and each header once.
func compareSent(t *testing.T, v requestVectors, got seen, method string, headers map[string]string, body string, values map[string]string) {
	t.Helper()
	if got.method != method || got.path != "/mcp" {
		t.Errorf("sent %s %s, want %s /mcp", got.method, got.path, method)
	}
	if want := substitute(body, values); got.body != want {
		t.Errorf("body\n got %s\nwant %s", got.body, want)
	}
	sent := map[string]string{}
	for name, values := range got.header {
		lower := strings.ToLower(name)
		if len(values) != 1 {
			t.Errorf("%s sent %d times", lower, len(values))
		}
		sent[lower] = values[0]
	}
	if got.host != "" {
		sent["host"] = got.host
	}
	for name, value := range headers {
		if want := substitute(value, values); sent[name] != want {
			t.Errorf("%s: got %q, want %q", name, sent[name], want)
		}
	}
	allowed := map[string]bool{}
	for name := range headers {
		allowed[name] = true
	}
	for _, name := range v.PlatformHeaders {
		allowed[name] = true
	}
	for name := range sent {
		if !allowed[name] {
			t.Errorf("sent %s, which no vector names", name)
		}
	}
	for _, name := range v.NeverSent {
		if _, ok := sent[name]; ok {
			t.Errorf("sent %s", name)
		}
	}
}

func TestVectorsTheSequenceByteForByte(t *testing.T) {
	var v requestVectors
	readVector(t, "requests.json", &v)
	for _, host := range []string{"127.0.0.1", "::1"} {
		t.Run(host, func(t *testing.T) {
			f := newFixture(t)
			fr := startFront(t, f, v.Pin.Tools, host)
			var asked []CredentialRequest
			var bearers []string
			b := makeBridge(t, fr, func(_ context.Context, r CredentialRequest) (Credentials, error) {
				asked = append(asked, r)
				token := fmt.Sprintf("synthetic-bearer-%d", len(asked))
				bearers = append(bearers, token)
				return Credentials{Bearer: token}, nil
			})
			var call sentVector
			for _, s := range v.Sequence {
				if s.Name == "call" {
					call = s
				}
			}
			// The package's gate observes the source before the call: that observation is the listing.
			done := callThroughGate(t, b.Tools(), "query", string(call.Arguments), "call-1")
			if !done.ran || done.err != nil {
				t.Fatalf("the call did not run: ran %v, %v (gate: %v)", done.ran, done.err, done.gateErr)
			}
			if done.gateErr != nil {
				t.Fatalf("the package refused the front's verified answer: %v", done.gateErr)
			}
			_ = b.Close()
			got := fr.requests()
			if len(got) != len(v.Sequence) || len(asked) != len(v.Sequence) {
				t.Fatalf("sent %v, asked %d times; want %d", fr.methods(), len(asked), len(v.Sequence))
			}
			for at, want := range v.Sequence {
				values := map[string]string{"{bearer}": bearers[at], "{session}": "session-0001", "{receiptSession}": done.receiptSession, "{snapshot}": f.snapshot}
				compareSent(t, v, got[at], want.Method, want.Headers, want.Body, values)
				wantAsked := CredentialRequest{Purpose: Purpose(want.Purpose), URL: fr.url, Method: want.Method}
				if want.Purpose == "call" {
					wantAsked.Tool, wantAsked.CallID = "query", "call-1"
				}
				if asked[at] != wantAsked {
					t.Errorf("asked %+v, want %+v", asked[at], wantAsked)
				}
			}
		})
	}
}

// The delegated call's three headers. The package begins a delegated invocation only under an opened
// principal, so this holds the helper's own request for a delegated call, after the same observation.
func TestVectorsTheDelegatedCallByteForByte(t *testing.T) {
	var v requestVectors
	readVector(t, "requests.json", &v)
	f := newFixture(t)
	fr := startFront(t, f, v.Pin.Tools, "127.0.0.1")
	d := v.Delegated
	var bearers []string
	b := makeBridge(t, fr, func(context.Context, CredentialRequest) (Credentials, error) {
		bearers = append(bearers, fmt.Sprintf("synthetic-bearer-%d", len(bearers)+1))
		proof, chain := d.Credentials.Proof, d.Credentials.Chain
		// The callback answers the delegation for every request; only the call carries it.
		return Credentials{Bearer: bearers[len(bearers)-1], Delegation: &Delegation{Authorization: d.Credentials.Authorization, Proof: &proof, Chain: &chain}}, nil
	})
	if _, err := b.CurrentDescriptorSnapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	const receiptSession = "agent-synthetic-receipt-session"
	params, err := b.callParams("query", d.Arguments, receiptSession)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.send(context.Background(), PurposeCall, "tools/call", params, CallAnswerBytes, &call{tool: "query", delegated: true}); err != nil {
		t.Fatal(err)
	}
	got := fr.requests()
	if methods := fr.methods(); strings.Join(methods, ",") != "initialize,notifications/initialized,tools/list,tools/call" {
		t.Fatalf("sent %v", methods)
	}
	for _, s := range got[:3] {
		for _, name := range []string{"Delegation-Authorization", "Dpop", "Delegation-Chain"} {
			if s.header.Get(name) != "" {
				t.Errorf("%s sent outside the call", name)
			}
		}
	}
	compareSent(t, v, got[3], http.MethodPost, d.Headers, d.Body, map[string]string{"{bearer}": bearers[3], "{session}": "session-0001", "{receiptSession}": receiptSession, "{snapshot}": f.snapshot})
	decoded, err := base64.RawURLEncoding.DecodeString(got[3].header.Get("Delegation-Chain"))
	if err != nil || string(decoded) != d.Credentials.Chain {
		t.Errorf("the chain is not the callback's text: %q", decoded)
	}
}

func (c answerCase) body(t *testing.T, s seen, f *fixture) []byte {
	values := map[string]string{"{id}": fmt.Sprint(s.id()), "{snapshot}": f.snapshot, "{statement}": statement, "{authority}": authority, "{session}": s.receiptSession()}
	if c.BodyParts == nil {
		if c.Body == nil {
			t.Fatalf("%s: no body", c.Name)
		}
		return []byte(substitute(*c.Body, values))
	}
	var out []byte
	for _, part := range c.BodyParts {
		var text string
		if json.Unmarshal(part, &text) == nil {
			out = append(out, substitute(text, values)...)
			continue
		}
		var encoded struct {
			Base64 string `json:"base64"`
		}
		if err := json.Unmarshal(part, &encoded); err != nil {
			t.Fatalf("%s: a body part is neither text nor base64", c.Name)
		}
		// Unpadded, as the platform's base64 reader takes it.
		raw, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(encoded.Base64, "="))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, raw...)
	}
	return out
}

func TestVectorsEachAnswerAndItsRefusal(t *testing.T) {
	var answers struct {
		Description  string            `json:"description"`
		Source       json.RawMessage   `json:"source"`
		Placeholders map[string]string `json:"placeholders"`
		Cases        []answerCase      `json:"cases"`
	}
	readVector(t, "answers.json", &answers)
	if len(answers.Cases) <= 80 {
		t.Fatalf("%d cases", len(answers.Cases))
	}
	for _, c := range answers.Cases {
		t.Run(c.Request+": "+c.Name, func(t *testing.T) {
			f := newFixture(t)
			fr := startFront(t, f, c.Tools, "127.0.0.1")
			fr.on(c.Request, func(s seen, w http.ResponseWriter) {
				if c.ContentType != nil {
					w.Header().Set("Content-Type", *c.ContentType)
				} else {
					w.Header()["Content-Type"] = nil
				}
				for name, value := range c.Headers {
					w.Header().Set(name, value)
				}
				if c.Request == "initialize" && c.Status == 200 && c.Headers["mcp-session-id"] != "" {
					fr.mu.Lock()
					fr.sessions[c.Headers["mcp-session-id"]] = true
					fr.mu.Unlock()
				}
				w.WriteHeader(c.Status)
				_, _ = w.Write(c.body(t, s, f))
			})
			b := makeBridge(t, fr, bearer("synthetic-bearer"))
			var err error
			if c.Request == "call" {
				tool := "query"
				if len(c.Tools) > 0 {
					tool = c.Tools[0]
				}
				done := callThroughGate(t, b.Tools(), tool, `{"id":7}`, "")
				if !done.ran {
					t.Fatalf("the package did not run the call: %v", done.gateErr)
				}
				err = done.err
			} else {
				_, err = b.CurrentDescriptorSnapshot(context.Background())
			}
			if c.Code == nil {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
			} else {
				var r *Refusal
				if !errors.As(err, &r) {
					t.Fatalf("not a refusal: %v", err)
				}
				if r.Code != Code(*c.Code) || r.Outcome != Outcome(c.Outcome) || r.FrontCode != c.FrontCode {
					t.Fatalf("got %s %s %q, want %s %s %q", r.Code, r.Outcome, r.FrontCode, *c.Code, c.Outcome, c.FrontCode)
				}
				if r.Failure().Outcome != c.Outcome || r.Failure().Code != "tool-failed" {
					t.Fatalf("the failure is %+v", r.Failure())
				}
			}
			// An answer is followed by the request sent again only where the vector says so: an
			// observation's second listing after a passing failure.
			method := map[string]string{"initialize": "initialize", "list": "tools/list", "call": "tools/call"}[c.Request]
			want := c.Sent
			if want == 0 {
				want = 1
			}
			if n := fr.count(method); n != want {
				t.Fatalf("%s sent %d times, want %d", method, n, want)
			}
		})
	}
}

// The client version the helper names on initialize is the release's: the TypeScript package's own
// version and its exact peer, and the version the lockfile records for both packages. One tag
// releases the two packages and the Go module at that one version.
func TestTheVersionIsTheReleasesVersion(t *testing.T) {
	read := func(path string, v any) {
		t.Helper()
		raw, err := os.ReadFile(filepath.FromSlash(path))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, v); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	var own struct {
		Version string            `json:"version"`
		Peers   map[string]string `json:"peerDependencies"`
	}
	read("../../packages/gateway-bridge/package.json", &own)
	var lock struct {
		Packages map[string]struct {
			Version string `json:"version"`
		} `json:"packages"`
	}
	read("../../package-lock.json", &lock)
	held := map[string]string{
		"packages/gateway-bridge/package.json version":      own.Version,
		"packages/gateway-bridge/package.json peer":         own.Peers["@judgment-pack/harness"],
		"package-lock.json packages/harness version":        lock.Packages["packages/harness"].Version,
		"package-lock.json packages/gateway-bridge version": lock.Packages["packages/gateway-bridge"].Version,
	}
	for where, version := range held {
		if version != Version {
			t.Errorf("%s is %q; the Go helper's Version is %q", where, version, Version)
		}
	}
}
