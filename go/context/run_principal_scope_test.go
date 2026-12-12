package runcontext

// Spec RFC 0030's amendment in the Go reader (agent #379): ES256 delegation statements (§2, Signing
// with a P-256 key) and a chain bound to one scope identifier (§2, Binding a chain to one scope
// identifier; §3, clause 9), against the specification's frozen cases and the library's own
// scope-binding vectors; the twin of packages/harness/principalScope.test.ts.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

const principalSpecDir = "../../contract/testdata/principal/"

type principalScopeCase struct {
	Name       string
	Chain      json.RawMessage
	Expect     string
	Link       *int
	Keys       map[string][]json.RawMessage
	Pin        json.RawMessage
	PinExpect  string
	Call       *principalScopeCall
	Reads      int
	At         string
	Fixed      *string
	Detail     string
	ChainNamed string `json:"-"`
}

type principalScopeCall struct {
	Audience PrincipalAudience
	Source   string
	Tool     string
	Effect   string
	ScopeID  json.RawMessage `json:"scopeId"`
}

// principalPins splits keys in the gateway's pin form, as written: a string is an Ed25519 key, an
// object a pin with the algorithm it names, never one read from the key.
func principalPins(t *testing.T, raw map[string][]json.RawMessage) (map[string][]string, map[string][]PrincipalKeyPin) {
	t.Helper()
	keys, pins := map[string][]string{}, map[string][]PrincipalKeyPin{}
	for host, list := range raw {
		for _, item := range list {
			var key string
			if json.Unmarshal(item, &key) == nil {
				keys[host] = append(keys[host], key)
				continue
			}
			var pin PrincipalKeyPin
			if err := json.Unmarshal(item, &pin); err != nil {
				t.Fatal(err)
			}
			pins[host] = append(pins[host], pin)
		}
	}
	return keys, pins
}

func principalScopeOutcome(t *testing.T, chain []byte, raw map[string][]json.RawMessage) (string, string) {
	t.Helper()
	keys, pins := principalPins(t, raw)
	pinned, err := PinPrincipalKeyPins(keys, pins)
	if err != nil {
		t.Fatalf("pinning: %v", err)
	}
	_, err = VerifyPrincipalChain(chain, pinned)
	if err == nil {
		return "ok", ""
	}
	var refused *DelegationRefused
	if !errors.As(err, &refused) {
		t.Fatalf("not a refusal: %v", err)
	}
	return refused.Refusal.Name, refused.Detail
}

func wantPrincipalLink(t *testing.T, detail string, link *int) {
	t.Helper()
	if link != nil && !strings.HasPrefix(detail, fmt.Sprintf("link %d ", *link)) && !strings.HasPrefix(detail, fmt.Sprintf("link %d:", *link)) {
		t.Fatalf("refused at %q, want link %d", detail, *link)
	}
}

func readPrincipalJSON(t *testing.T, path string, into any) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestPrincipalSpecCopiesAreTheCitedBytes(t *testing.T) {
	var citation struct {
		Files []struct {
			Copy, Sha256 string
			Cases        int
		}
	}
	readPrincipalJSON(t, principalSpecDir+"spec-citation.json", &citation)
	if len(citation.Files) != 5 {
		t.Fatalf("the citation names %d copies", len(citation.Files))
	}
	for _, file := range citation.Files {
		var parsed struct {
			Cases, Vectors, Statements, Requests []json.RawMessage
			Unbound                              json.RawMessage
		}
		raw := readPrincipalJSON(t, principalSpecDir+file.Copy, &parsed)
		sum := sha256.Sum256(raw)
		cases := len(parsed.Cases) + len(parsed.Vectors) + len(parsed.Statements) + len(parsed.Requests)
		if parsed.Unbound != nil {
			cases++
		}
		if hex.EncodeToString(sum[:]) != file.Sha256 || cases != file.Cases {
			t.Fatalf("%s is not the bytes the specification states (%d cases)", file.Copy, cases)
		}
	}
}

func TestPrincipalES256SpecStatements(t *testing.T) {
	var spec struct {
		Keys  map[string][]json.RawMessage
		Cases []principalScopeCase
	}
	readPrincipalJSON(t, principalSpecDir+"spec-es256-statements.json", &spec)
	if len(spec.Cases) != 55 {
		t.Fatalf("%d cases", len(spec.Cases))
	}
	for _, c := range spec.Cases {
		t.Run(c.Name, func(t *testing.T) {
			if c.PinExpect == "refused" {
				keys, pins := principalPins(t, map[string][]json.RawMessage{"desk": {c.Pin}})
				if _, err := PinPrincipalKeyPins(keys, pins); !errors.Is(err, ErrPrincipalInputInvalid) {
					t.Fatalf("pin %s admitted: %v", c.Pin, err)
				}
			}
			keys := spec.Keys
			if c.Keys != nil {
				keys = c.Keys
			}
			got, detail := principalScopeOutcome(t, c.Chain, keys)
			if got != c.Expect {
				t.Fatalf("got %s (%s), want %s", got, detail, c.Expect)
			}
			wantPrincipalLink(t, detail, c.Link)
		})
	}
}

func TestPrincipalAlgorithmIsThePins(t *testing.T) {
	var spec struct{ Keys map[string][]json.RawMessage }
	readPrincipalJSON(t, principalSpecDir+"spec-es256-statements.json", &spec)
	keys, pins := principalPins(t, spec.Keys)
	ed, p256 := keys["desk"][0], pins["desk"][0].Key
	for name, try := range map[string]func() error{
		// A compressed point given as an Ed25519 key is held to that key's form: refused, not read as P-256.
		"point as an Ed25519 key": func() error { _, err := PinPrincipalKeys(map[string][]string{"desk": {p256}}); return err },
		"Ed25519 key as ES256": func() error {
			_, err := PinPrincipalKeyPins(nil, map[string][]PrincipalKeyPin{"desk": {{Alg: "ES256", Key: ed}}})
			return err
		},
		"a pin of alg Ed25519": func() error {
			_, err := PinPrincipalKeyPins(nil, map[string][]PrincipalKeyPin{"desk": {{Alg: "Ed25519", Key: ed}}})
			return err
		},
		"seventeen keys": func() error {
			_, err := PinPrincipalKeyPins(map[string][]string{"desk": slices.Repeat([]string{ed}, 9)}, map[string][]PrincipalKeyPin{"desk": slices.Repeat([]PrincipalKeyPin{{Alg: "ES256", Key: p256}}, 8)})
			return err
		},
	} {
		if err := try(); !errors.Is(err, ErrPrincipalInputInvalid) {
			t.Fatalf("%s: pinned (%v)", name, err)
		}
	}
	pinned, err := PinPrincipalKeyPins(nil, map[string][]PrincipalKeyPin{"desk": {{Alg: "ES256", Key: p256}}})
	if err != nil || len(pinned["desk"]) != 1 {
		t.Fatalf("a host pinned by pins alone: %v", err)
	}
	for id, key := range pinned["desk"] {
		if key.Alg != PrincipalAlgES256 || len(key.Key) != 33 || id != principalKeyID(key.Key) {
			t.Fatalf("pinned %+v as %s", key, id)
		}
	}
}

func TestPrincipalP256Decompression(t *testing.T) {
	even, problem := PrincipalP256Point("026ff03b949241ce1dadd43519e6960e0a85b41a69a05c328103aa2bce1594ca16")
	odd, problem2 := PrincipalP256Point("0307810ea974cea5773e63b897f37e3be9a09e7a5fe9b971a44d1065ac2a3a9311")
	if problem != "" || problem2 != "" || len(even) != 65 || len(odd) != 65 || even[0] != 4 || even[64]&1 != 0 || odd[64]&1 != 1 {
		t.Fatalf("decompressed %x %q, %x %q", even, problem, odd, problem2)
	}
	for key, want := range map[string]string{
		"04" + strings.Repeat("00", 64):                                      "key-malformed",
		"04" + strings.Repeat("00", 32):                                      "key-malformed",
		"02" + strings.Repeat("AB", 32):                                      "key-malformed",
		"02ffffffff00000001000000000000000000000000ffffffffffffffffffffffff": "key-not-canonical",
		"020000000000000000000000000000000000000000000000000000000000000001": "key-not-on-curve",
	} {
		if point, got := PrincipalP256Point(key); got != want || point != nil {
			t.Fatalf("%s: %q, want %q", key, got, want)
		}
	}
}

func TestPrincipalEd25519SpecStatementsUnchanged(t *testing.T) {
	var spec struct {
		Keys    map[string][]string
		Vectors []principalScopeCase
	}
	readPrincipalJSON(t, principalSpecDir+"spec-ed25519-statements.json", &spec)
	if len(spec.Vectors) != 39 {
		t.Fatalf("%d cases", len(spec.Vectors))
	}
	for _, c := range spec.Vectors {
		if got := principalOutcome(t, c.Chain, spec.Keys); got != c.Expect {
			t.Fatalf("%s: got %s, want %s", c.Name, got, c.Expect)
		}
	}
}

type principalScopeVectors struct {
	Keys                           map[string][]json.RawMessage
	Software                       PrincipalSoftware
	Audience                       string
	Statements, Requests, Bindings []json.RawMessage
}

func loadPrincipalScope(t *testing.T) (principalScopeVectors, map[string]principalScopeCase) {
	t.Helper()
	var v principalScopeVectors
	readPrincipalJSON(t, "../../contract/vectors/principal/scope-binding.json", &v)
	chains := map[string]principalScopeCase{}
	for _, raw := range v.Statements {
		var c principalScopeCase
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		chains[c.Name] = c
	}
	return v, chains
}

// principalScopeCaseOf reads a request or binding case, whose chain names a statement case.
func principalScopeCaseOf(t *testing.T, raw json.RawMessage) principalScopeCase {
	t.Helper()
	var c principalScopeCase
	var named struct{ Chain string }
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &named); err != nil {
		t.Fatal(err)
	}
	c.ChainNamed = named.Chain
	return c
}

func TestPrincipalScopeBindingStatements(t *testing.T) {
	v, chains := loadPrincipalScope(t)
	if len(v.Statements) != 17 {
		t.Fatalf("%d statements", len(v.Statements))
	}
	for _, raw := range v.Statements {
		var c principalScopeCase
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		t.Run(c.Name, func(t *testing.T) {
			got, detail := principalScopeOutcome(t, c.Chain, v.Keys)
			if got != c.Expect {
				t.Fatalf("got %s (%s), want %s", got, detail, c.Expect)
			}
			wantPrincipalLink(t, detail, c.Link)
		})
	}
	keys, pins := principalPins(t, v.Keys)
	pinned, err := PinPrincipalKeyPins(keys, pins)
	if err != nil {
		t.Fatal(err)
	}
	bound, err := VerifyPrincipalChain(chains["bound-chain"].Chain, pinned)
	if err != nil || bound.ScopeID != "scope-a" {
		t.Fatalf("bound chain: %v %+v", err, bound)
	}
	unbound, err := VerifyPrincipalChain(chains["unbound-root"].Chain, pinned)
	if err != nil || unbound.ScopeID != "" {
		t.Fatalf("unbound chain: %v %+v", err, unbound)
	}
}

func TestPrincipalScopeIdentifierForm(t *testing.T) {
	for _, s := range []string{"scope-a", "Scope-A é", strings.Repeat("s", 128), strings.Repeat("é", 64)} {
		if !PrincipalScopeIdentifier(s) {
			t.Fatalf("%q refused", s)
		}
	}
	for _, s := range []string{"", "unscoped", strings.Repeat("é", 65), "a\tb", "a\nb", "a​b", "a‮b", "ab", "a﷐b", "a͸b", "a\U0002ebf0b", "\xed\xa0\x80", "a\xffb", "a️b", "a­b"} {
		if PrincipalScopeIdentifier(s) {
			t.Fatalf("%q admitted", s)
		}
	}
}

func TestPrincipalSpecScopeBindingStatements(t *testing.T) {
	for _, file := range []string{"spec-scope-binding.json", "spec-scope-binding-es256.json"} {
		var spec struct {
			Keys       map[string][]json.RawMessage
			Statements []principalScopeCase
		}
		readPrincipalJSON(t, principalSpecDir+file, &spec)
		for _, c := range spec.Statements {
			t.Run(file+"/"+c.Name, func(t *testing.T) {
				got, detail := principalScopeOutcome(t, c.Chain, spec.Keys)
				if got != c.Expect {
					t.Fatalf("got %s (%s), want %s", got, detail, c.Expect)
				}
				wantPrincipalLink(t, detail, c.Link)
			})
		}
	}
}

// principalScopeOpen opens a chain of the scope-binding vectors, by name, with an admission port
// that admits and counts its reads.
func principalScopeOpen(t *testing.T, v principalScopeVectors, chain json.RawMessage, at string, reads *int) *OpenedPrincipal {
	t.Helper()
	keys, pins := principalPins(t, v.Keys)
	opened, err := OpenPrincipal(&RunPrincipal{Chain: chain, Keys: keys, Pins: pins, Software: v.Software, Audience: v.Audience,
		Admission: func(context.Context, PrincipalAdmissionRead) ([]byte, error) {
			*reads++
			return []byte(`{"admission":"admit"}`), nil
		},
		Clock: func() (time.Time, error) { return time.Parse(time.RFC3339Nano, at) }})
	if err != nil {
		t.Fatal(err)
	}
	return opened
}

func TestPrincipalScopeBindingRequests(t *testing.T) {
	v, chains := loadPrincipalScope(t)
	if len(v.Requests) != 7 {
		t.Fatalf("%d requests", len(v.Requests))
	}
	for _, raw := range v.Requests {
		r := principalScopeCaseOf(t, raw)
		t.Run(r.Name, func(t *testing.T) {
			at := r.At
			if at == "" {
				at = "2026-10-30T01:00:00.000Z"
			}
			reads := 0
			principal := principalScopeOpen(t, v, chains[r.ChainNamed].Chain, at, &reads)
			audience := r.Call.Audience
			call := PrincipalCall{Audience: &audience, Source: r.Call.Source, Tool: r.Call.Tool, Effect: r.Call.Effect}
			if r.Call.ScopeID != nil {
				// A gateway source: its scopeId is the one its mapping fixes, null for none.
				call.Gateway = true
				if string(r.Call.ScopeID) != "null" && json.Unmarshal(r.Call.ScopeID, &call.ScopeID) != nil {
					t.Fatal("scopeId")
				}
			}
			refusal, err := principal.AdmitPrincipalCall(context.Background(), call, true)
			if err != nil {
				t.Fatal(err)
			}
			got := "admit"
			if refusal != nil {
				got = refusal.Name
			}
			if got != r.Expect || reads != r.Reads {
				t.Fatalf("got %s after %d reads, want %s after %d", got, reads, r.Expect, r.Reads)
			}
		})
	}
}

func TestPrincipalScopeBindingAtBinding(t *testing.T) {
	v, chains := loadPrincipalScope(t)
	if len(v.Bindings) != 5 {
		t.Fatalf("%d bindings", len(v.Bindings))
	}
	for _, raw := range v.Bindings {
		b := principalScopeCaseOf(t, raw)
		t.Run(b.Name, func(t *testing.T) {
			ran := &principalRan{}
			tools := principalTools(ran, nil, nil)
			for _, tool := range tools {
				if tool.Name == "query" {
					tool.Source.GatewayScope.Scope = ""
					if b.Fixed != nil {
						tool.Source.GatewayScope.Scope = *b.Fixed
					}
				}
			}
			gate, byName, _ := sourceGate(t, tools, Defaults, false)
			reads := 0
			gate.UsePrincipal(principalScopeOpen(t, v, chains[b.ChainNamed].Chain, "2026-10-30T01:00:00.000Z", &reads))
			refused := map[string]string{}
			for _, notice := range gate.TakeNotices() {
				if g := notice.Guardrail; g != nil && g.Reason != nil && *g.Reason == "delegation refused" {
					if g.Refusal == nil || g.Principal == nil {
						t.Fatalf("binding notice %+v", g)
					}
					refused[g.Tool] = g.Refusal.Name + ": " + g.Detail
				}
			}
			if b.Expect == "admit" {
				if len(refused) != 0 {
					t.Fatalf("refused at binding: %v", refused)
				}
				if _, err := callThrough(gate, byName, "tickets__query", `{}`); err != nil || !slices.Equal(ran.get(), []string{"query"}) {
					t.Fatalf("call: %v, ran %v", err, ran.get())
				}
				return
			}
			// Under a bound chain the unmapped records source, a gateway source too, is refused at binding beside it.
			want := []string{"tickets__query"}
			if b.ChainNamed == "bound-root" {
				want = []string{"records__lookup", "tickets__query"}
			}
			names := make([]string, 0, len(refused))
			for name := range refused {
				names = append(names, name)
			}
			slices.Sort(names)
			if !slices.Equal(names, want) || !strings.HasPrefix(refused["tickets__query"], b.Expect+": ") || !strings.Contains(refused["tickets__query"], b.Detail) {
				t.Fatalf("refused at binding: %v", refused)
			}
			if _, err := callThrough(gate, byName, "tickets__query", `{}`); err == nil || len(ran.get()) != 0 || reads != 0 {
				t.Fatalf("call sent: %v, ran %v, %d reads", err, ran.get(), reads)
			}
		})
	}
}

func TestGatewayReceiptHeldToTheDelegatedScope(t *testing.T) {
	v := receiptVectors(t)
	endpoint := "https://example.invalid/mcp"
	snapshot, approval := receiptSnapshot(&endpoint), receiptApproval(&endpoint)
	envelope, trust, key := syntheticReceipt(t, v, &endpoint)
	verify := func(delegated bool, scope string) string {
		t.Helper()
		_, _, err := VerifyGatewayResult(context.Background(), receiptOuter(t, envelope), trust, approval, snapshot, v.Tool, v.Args, GatewayExecutionContext{ReceiptSession: v.Session, Delegated: delegated, Scope: scope}, GatewayReceiptEnvelopeBytes)
		if err == nil {
			return "verified"
		}
		var refusal *GatewayReceiptRefusal
		if !errors.As(err, &refusal) {
			t.Fatal(err)
		}
		return refusal.Check
	}
	type held struct {
		delegated   bool
		scope, want string
	}
	// A receipt of no scope: verified with no delegation and under an unbound chain, withheld under a bound one.
	for _, c := range []held{{false, "", "verified"}, {true, "", "verified"}, {true, "scope-a", GatewayCheckScope}} {
		if got := verify(c.delegated, c.scope); got != c.want {
			t.Fatalf("no scope, %+v: %s", c, got)
		}
	}
	receipt := envelope["receipt"].(map[string]any)
	receipt["scope"] = "scope-a"
	receiptSign(receipt, key)
	// A receipt of scope-a: verified with no delegation and under a chain bound to it, withheld under any other.
	for _, c := range []held{{false, "", "verified"}, {true, "scope-a", "verified"}, {true, "", GatewayCheckScope}, {true, "scope-b", GatewayCheckScope}} {
		if got := verify(c.delegated, c.scope); got != c.want {
			t.Fatalf("scope-a, %+v: %s", c, got)
		}
	}
}
