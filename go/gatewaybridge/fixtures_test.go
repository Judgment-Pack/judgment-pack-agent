package gatewaybridge

// Synthetic fixtures for the helper's tests, the Go twin of the TypeScript helper's
// testing/fixtures.ts and testing/front.ts. Every key, digest, token and name here is made up: the
// binding is tickets@sha256:aa…, the run capture's statement digest is one repeated hex pair, and
// the signing key is generated per test run.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
)

const (
	platform         = "tickets"
	authority        = "gateway:test"
	queryDescriptor  = "sha256:d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1d1"
	siblingDescripto = "sha256:d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2d2"
	updateDescriptor = "sha256:d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3"
	querySchema      = `{"type":"object","properties":{"id":{"type":"integer"}},"required":["id"]}`
)

var (
	binding   = "tickets@sha256:" + strings.Repeat("a", 64)
	statement = "sha256:" + strings.Repeat("b2", 32)
)

// canon is the fixtures' canonical JSON: members sorted, as JSON.stringify writes each value.
func canon(v any) string {
	switch value := v.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(value)
	case string:
		return runcontext.QuoteJSON(value)
	case int:
		return strconv.Itoa(value)
	case json.Number:
		return value.String()
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	case []any:
		parts := make([]string, len(value))
		for i, item := range value {
			parts[i] = canon(item)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case map[string]any:
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, key := range keys {
			parts[i] = runcontext.QuoteJSON(key) + ":" + canon(value[key])
		}
		return "{" + strings.Join(parts, ",") + "}"
	}
	panic(fmt.Sprintf("canon: %T", v))
}

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func commit(label string, v any) string {
	return digestOf(append(make([]byte, 32), []byte(label+canon(v))...))
}

func taxonomyMaps() map[string]map[string]any {
	return map[string]map[string]any{
		"query":   {"operation": "read", "effect": "read-external"},
		"sibling": {"operation": "read", "effect": "read-external", "experimental": true},
		"update":  {"operation": "propose", "effect": "propose"},
	}
}

func approval() *runcontext.DescriptorApproval {
	experimental := true
	return &runcontext.DescriptorApproval{Platform: platform, Binding: binding, Operation: "live", ToolTaxonomies: map[string]*runcontext.ToolTaxonomy{
		"query":   {Operation: "read", Effect: "read-external"},
		"sibling": {Operation: "read", Effect: "read-external", Experimental: &experimental},
		"update":  {Operation: "propose", Effect: "propose"},
	}}
}

func snapshotBytes() []byte {
	t := taxonomyMaps()
	return []byte(canon(map[string]any{
		"snapshotVersion": "3", "operation": "live", "platform": platform, "binding": binding, "capturedAt": "2026-10-25T00:00:00Z", "policy": 1,
		"server": map[string]any{"name": "fixture", "version": "1"},
		"tools": map[string]any{
			"query":   map[string]any{"taxonomy": t["query"], "descriptorDigest": queryDescriptor, "description": "Reads one ticket.", "inputSchemaText": querySchema},
			"sibling": map[string]any{"taxonomy": t["sibling"], "descriptorDigest": siblingDescripto},
			"update":  map[string]any{"taxonomy": t["update"], "descriptorDigest": updateDescriptor},
		},
	}))
}

type fixture struct {
	key      ed25519.PrivateKey
	keyID    string
	bytes    []byte
	snapshot string
	trust    runcontext.GatewayReceiptTrust
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	data := snapshotBytes()
	snapshot, err := runcontext.DescriptorSnapshotDigest(data)
	if err != nil {
		t.Fatalf("the fixture snapshot does not read: %v", err)
	}
	run := runcontext.GatewayDescriptorPair{Snapshot: snapshot, Statement: statement, Binding: binding}
	trust := runcontext.GatewayReceiptTrust{PublicKey: hex.EncodeToString(public), Authority: authority,
		Descriptors: map[string]runcontext.GatewayDescriptorPin{"tickets": {Approved: []runcontext.GatewayDescriptorPair{run}, Run: run}}}
	return &fixture{key: private, keyID: digestOf(public)[7:39], bytes: data, snapshot: snapshot, trust: trust}
}

// pin is the pin the host would give for tools, query where none are named.
func (f *fixture) pin(tools ...string) Pin {
	if len(tools) == 0 {
		tools = []string{"query"}
	}
	trust := copyTrust(&f.trust)
	return Pin{Snapshot: append([]byte{}, f.bytes...), Digest: f.snapshot, Approval: approval(), Trust: &trust, Tools: tools}
}

var artifact = map[string]any{"content": []any{map[string]any{"type": "text", "text": "ticket seven"}}, "structuredContent": map[string]any{"id": json.Number("7")}}

// envelope is the front's signed envelope for one call, in the session the call named.
func (f *fixture) envelope(tool string, args any, session string) map[string]any {
	call := map[string]any{"tool": tool, "arguments": args}
	receipt := map[string]any{
		"receiptVersion": "3", "sessionId": session, "callIndex": 0, "prevSignature": nil, "kind": "acquisition", "authority": authority, "source": platform + "/live",
		"argumentsCommitment": commit("args:", call), "resultDigest": digestOf([]byte(canon(artifact))),
		"acquisition": map[string]any{"shape": "mcp", "statement": commit("statement:", canon(call)),
			"adapter":  map[string]any{"name": "adapter-mcp", "version": "0", "digest": "sha256:" + strings.Repeat("1", 64)},
			"endpoint": nil, "snapshot": nil, "peerIdentity": nil, "schema": nil, "upstreamToken": nil, "observedAt": "2026-10-25T00:00:00Z",
			"descriptorProvenance": map[string]any{"snapshot": f.snapshot, "statement": statement, "binding": binding}},
		"keyId": f.keyID,
	}
	receipt["signature"] = hex.EncodeToString(ed25519.Sign(f.key, []byte("judgment-pack-gateway/receipt/3:"+canon(receipt))))
	return map[string]any{"session": session, "result": artifact, "receipt": receipt, "salts": map[string]any{"args": strings.Repeat("0", 64), "statement": strings.Repeat("0", 64)}}
}

// listed is the listing entry the front serves for one approved tool (the gateway's descriptor_start.go).
func (f *fixture) listed(tool string) map[string]any {
	t := taxonomyMaps()[tool]
	descriptor := map[string]string{"query": queryDescriptor, "sibling": siblingDescripto, "update": updateDescriptor}[tool]
	meta := map[string]any{"operation": t["operation"], "effect": t["effect"], "descriptorDigest": descriptor, snapshotMeta: f.snapshot, statementMeta: statement}
	if t["experimental"] == true {
		meta["experimental"] = true
	}
	return map[string]any{"name": platform + "." + tool, "description": "served", "inputSchema": map[string]any{"type": "object"}, "_meta": meta}
}

// seen is one request the front read.
type seen struct {
	method string
	path   string
	header http.Header
	host   string
	body   string
	json   map[string]any
}

func (s seen) id() any { return s.json["id"] }

func (s seen) receiptSession() string {
	params, _ := s.json["params"].(map[string]any)
	meta, _ := params["_meta"].(map[string]any)
	text, _ := meta[sessionMeta].(string)
	return text
}

type handler func(s seen, w http.ResponseWriter)

// front is a scripted front on a loopback port, holding the profile of the gateway's MCP front
// (go/mcp_http.go and go/mcp.go of the gateway): initialize sets Mcp-Session-Id, the notification is
// answered 202, an unknown session 404 with code transport_session_unknown, DELETE ends a session,
// and every answer is application/json. Each kind's answer can be replaced by a test.
type front struct {
	t        *testing.T
	fixture  *fixture
	tools    []string
	server   *httptest.Server
	url      string
	mu       sync.Mutex
	seen     []seen
	sessions map[string]bool
	minted   int
	handlers map[string]handler
}

func startFront(t *testing.T, f *fixture, tools []string, host string) *front {
	t.Helper()
	if len(tools) == 0 {
		tools = []string{"query"}
	}
	fr := &front{t: t, fixture: f, tools: tools, sessions: map[string]bool{}, handlers: map[string]handler{}}
	listener, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Skipf("no loopback listener on %s: %v", host, err)
	}
	fr.server = httptest.NewUnstartedServer(http.HandlerFunc(fr.serve))
	fr.server.Listener.Close()
	fr.server.Listener = listener
	fr.server.Start()
	fr.url = fr.server.URL + "/mcp"
	t.Cleanup(func() {
		fr.server.CloseClientConnections()
		fr.server.Close()
	})
	return fr
}

func (fr *front) on(kind string, h handler) *front {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	fr.handlers[kind] = h
	return fr
}

func (fr *front) expire() {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	fr.sessions = map[string]bool{}
}

func (fr *front) requests() []seen {
	fr.mu.Lock()
	defer fr.mu.Unlock()
	return append([]seen{}, fr.seen...)
}

// methods is every request by its JSON-RPC method, or DELETE.
func (fr *front) methods() []string {
	out := []string{}
	for _, s := range fr.requests() {
		if s.method == http.MethodDelete {
			out = append(out, "DELETE")
		} else {
			out = append(out, fmt.Sprint(s.json["method"]))
		}
	}
	return out
}

func (fr *front) count(method string) int {
	n := 0
	for _, m := range fr.methods() {
		if m == method {
			n++
		}
	}
	return n
}

func reply(w http.ResponseWriter, status int, body any, headers map[string]string) {
	text, ok := body.(string)
	if !ok {
		text = canon(body)
	}
	w.Header().Set("Content-Type", "application/json")
	for name, value := range headers {
		w.Header().Set(name, value)
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, text)
}

func rpc(s seen, result any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": s.id(), "result": result}
}

func (fr *front) serve(w http.ResponseWriter, r *http.Request) {
	data, _ := io.ReadAll(r.Body)
	s := seen{method: r.Method, path: r.URL.Path, header: r.Header.Clone(), host: r.Host, body: string(data)}
	if len(data) > 0 {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		_ = decoder.Decode(&s.json)
	}
	kind := "call"
	switch {
	case r.Method == http.MethodDelete:
		kind = "end"
	case s.json["method"] == "initialize":
		kind = "initialize"
	case s.json["method"] == "notifications/initialized":
		kind = "initialized"
	case s.json["method"] == "tools/list":
		kind = "list"
	}
	fr.mu.Lock()
	fr.seen = append(fr.seen, s)
	h := fr.handlers[kind]
	fr.mu.Unlock()
	if h != nil {
		h(s, w)
		return
	}
	fr.profile(kind, s, w)
}

// profile is what the front's design answers.
func (fr *front) profile(kind string, s seen, w http.ResponseWriter) {
	if kind != "initialize" {
		session := s.header.Get("Mcp-Session-Id")
		fr.mu.Lock()
		known := fr.sessions[session]
		fr.mu.Unlock()
		if session == "" {
			reply(w, 400, map[string]any{"error": "Mcp-Session-Id is required", "code": "transport_session_required"}, nil)
			return
		}
		if !known {
			reply(w, 404, map[string]any{"error": "no such session", "code": "transport_session_unknown"}, nil)
			return
		}
	}
	switch kind {
	case "initialize":
		fr.mu.Lock()
		fr.minted++
		session := fmt.Sprintf("session-%04d", fr.minted)
		fr.sessions[session] = true
		fr.mu.Unlock()
		reply(w, 200, rpc(s, map[string]any{"protocolVersion": ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{"name": authority, "version": "0.58.0"}, "instructions": "fixture"}), map[string]string{"Mcp-Session-Id": session})
	case "initialized":
		w.WriteHeader(202)
	case "list":
		tools := []any{}
		for _, tool := range fr.tools {
			tools = append(tools, fr.fixture.listed(tool))
		}
		tools = append(tools, map[string]any{"name": "engine.seal", "inputSchema": map[string]any{"type": "object"}})
		reply(w, 200, rpc(s, map[string]any{"tools": tools}), nil)
	case "end":
		session := s.header.Get("Mcp-Session-Id")
		fr.mu.Lock()
		delete(fr.sessions, session)
		fr.mu.Unlock()
		reply(w, 200, map[string]any{"ended": session}, nil)
	default:
		params, _ := s.json["params"].(map[string]any)
		name, _ := params["name"].(string)
		_, tool, _ := strings.Cut(name, ".")
		signed := fr.fixture.envelope(tool, params["arguments"], s.receiptSession())
		reply(w, 200, rpc(s, map[string]any{"content": []any{map[string]any{"type": "text", "text": canon(signed)}}, "structuredContent": signed}), nil)
	}
}

// bearer is a callback answering one fixed bearer.
func bearer(text string) CredentialsFunc {
	return func(context.Context, CredentialRequest) (Credentials, error) { return Credentials{Bearer: text}, nil }
}

// make is the helper for a front, with the front's tools pinned.
func makeBridge(t *testing.T, fr *front, credentials CredentialsFunc, change ...func(*Options)) *Bridge {
	t.Helper()
	options := Options{Endpoint: fr.url, Credentials: credentials, Source: Source{ID: "tickets", Trust: "connected"}, Pin: fr.fixture.pin(fr.tools...)}
	for _, c := range change {
		c(&options)
	}
	b, err := New(options)
	if err != nil {
		t.Fatalf("the helper was not made: %v", err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

// gated is one call run as the package runs it: the helper's own declarations declared, a source
// gate over them, and the call through the gate, which begins the gateway invocation. It returns what
// the helper's executor answered and what the gate did.
type gated struct {
	ran            bool
	result         runcontext.ToolResult
	err            error
	gateResult     runcontext.ToolResult
	gateErr        error
	receiptSession string
	// declared is the package's refusal of the declarations, where it refused them.
	declared error
}

func callThroughGate(t *testing.T, tools []runcontext.HostTool, tool, args, callID string) gated {
	t.Helper()
	var out gated
	declared, err := runcontext.DeclareSources(tools, nil)
	if err != nil {
		out.declared = err
		return out
	}
	var offered *runcontext.HostTool
	for i := range declared.HostTools {
		if declared.HostTools[i].SourceTool == tool {
			offered = &declared.HostTools[i]
		}
	}
	if offered == nil {
		t.Fatalf("no declaration of %s", tool)
	}
	rows := []contract.ProvenanceSourceFigures{}
	policy := runcontext.Defaults
	gate := runcontext.NewSourceGate(declared, &policy, "marker", "json-schema", func() *[]contract.ProvenanceSourceFigures { return &rows }, nil)
	ctx := context.Background()
	if callID != "" {
		ctx = runcontext.WithCallID(ctx, callID)
	}
	out.gateResult, out.gateErr = gate.Call(ctx, offered.Name, json.RawMessage(args), func(c context.Context, a json.RawMessage) (runcontext.ToolResult, error) {
		out.ran = true
		if invocation, ok := runcontext.GatewayInvocation(c); ok {
			out.receiptSession = invocation.ReceiptSession
		}
		out.result, out.err = offered.Execute(c, a)
		return out.result, out.err
	})
	return out
}
