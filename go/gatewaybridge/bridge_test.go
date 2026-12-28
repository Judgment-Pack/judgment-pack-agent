package gatewaybridge

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
)

// canary is a plainly fake credential that must never appear in an error, a log or a print.
const canary = "synthetic-canary-credential-7f3a"

func refusalOf(t *testing.T, err error) *Refusal {
	t.Helper()
	var r *Refusal
	if !errors.As(err, &r) {
		t.Fatalf("not a refusal: %v", err)
	}
	return r
}

func wantRefusal(t *testing.T, err error, code Code, outcome Outcome) *Refusal {
	t.Helper()
	r := refusalOf(t, err)
	if r.Code != code || r.Outcome != outcome {
		t.Fatalf("got %s %s, want %s %s", r.Code, r.Outcome, code, outcome)
	}
	return r
}

// noCanary holds every printed form of an error free of the canary, and of any net/http error.
func noCanary(t *testing.T, err error) {
	t.Helper()
	for _, form := range []string{err.Error(), fmt.Sprintf("%v %+v %#v %s %q", err, err, err, err, err)} {
		if strings.Contains(form, canary) {
			t.Fatalf("the canary is in %q", form)
		}
	}
	var u *url.Error
	if errors.As(err, &u) {
		t.Fatalf("the refusal carries a net/http error: %v", u)
	}
}

func observe(b *Bridge) error {
	_, err := b.CurrentDescriptorSnapshot(context.Background())
	return err
}

// Each redirect form, on initialize and on a call, is refused redirected with nothing followed and no
// credential in the refusal; the second server sees nothing.
func TestRedirectsAreNeverFollowed(t *testing.T) {
	f := newFixture(t)
	elsewhere := startFront(t, f, nil, "127.0.0.1")
	forms := []struct {
		status   int
		location string
	}{
		{301, elsewhere.url}, {302, elsewhere.url}, {303, elsewhere.url}, {307, elsewhere.url}, {308, elsewhere.url},
		{302, "/mcp"}, {300, elsewhere.url}, {304, ""}, {302, ""}, {307, "http://%zz/"},
	}
	for _, form := range forms {
		for _, kind := range []string{"initialize", "call"} {
			t.Run(fmt.Sprintf("%s %d %q", kind, form.status, form.location), func(t *testing.T) {
				fr := startFront(t, f, nil, "127.0.0.1")
				fr.on(kind, func(_ seen, w http.ResponseWriter) {
					if form.location != "" {
						w.Header().Set("Location", form.location)
					}
					w.WriteHeader(form.status)
				})
				b := makeBridge(t, fr, bearer(canary))
				var err error
				if kind == "call" {
					done := callThroughGate(t, b.Tools(), "query", `{"id":7}`, "")
					err = done.err
				} else {
					err = observe(b)
				}
				wantRefusal(t, err, Redirected, NotStarted)
				noCanary(t, err)
				if n := len(elsewhere.requests()); n != 0 {
					t.Fatalf("the redirect was followed: %d requests elsewhere", n)
				}
			})
		}
	}
}

// The client's own CheckRedirect refuses every redirect, whatever the round trip let through.
func TestTheClientRefusesEveryRedirectItself(t *testing.T) {
	c := client(ownTransport())
	if c.CheckRedirect == nil || !errors.Is(c.CheckRedirect(&http.Request{}, nil), errRedirected) {
		t.Fatal("the client's CheckRedirect does not refuse")
	}
	if c.Jar != nil {
		t.Fatal("the client keeps cookies")
	}
}

// The round trip refuses a 3xx before the client reads it, its Location or none.
func TestTheRoundTripRefusesEvery3xx(t *testing.T) {
	f := newFixture(t)
	for _, status := range []int{300, 301, 304, 308, 399} {
		fr := startFront(t, f, nil, "127.0.0.1")
		fr.on("call", func(_ seen, w http.ResponseWriter) { w.WriteHeader(status) })
		request, _ := http.NewRequest(http.MethodPost, fr.url, strings.NewReader("{}"))
		response, err := (noRedirect{transport: ownTransport()}).RoundTrip(request)
		if !errors.Is(err, errRedirected) || response != nil {
			t.Fatalf("%d passed the round trip: %v", status, err)
		}
	}
}

// One resend at most, only for the front's unknown-session answer, the new session opened once for
// every request that met it, under the race detector.
func TestTheResendAndItsBoundsUnderConcurrency(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	var asked atomic.Int64
	b := makeBridge(t, fr, func(context.Context, CredentialRequest) (Credentials, error) {
		asked.Add(1)
		return Credentials{Bearer: "synthetic-bearer"}, nil
	})
	if err := observe(b); err != nil {
		t.Fatal(err)
	}
	fr.expire()
	const waiters = 8
	var wg sync.WaitGroup
	errs := make([]error, waiters)
	for i := range waiters {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = observe(b)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("a resend failed: %v", err)
		}
	}
	if n := fr.count("initialize"); n != 2 {
		t.Fatalf("%d initializes for one expiry", n)
	}
	if n := fr.count("tools/list"); n > 1+2*waiters || n < 1+waiters+1 {
		t.Fatalf("%d listings", n)
	}
	if int(asked.Load()) != len(fr.requests()) {
		t.Fatalf("the callback was asked %d times for %d requests", asked.Load(), len(fr.requests()))
	}

	// A second unknown-session answer is the named expiry, after exactly one resend.
	fr2 := startFront(t, f, nil, "127.0.0.1")
	fr2.on("list", func(_ seen, w http.ResponseWriter) {
		reply(w, 404, map[string]any{"error": "no such session", "code": "transport_session_unknown"}, nil)
	})
	b2 := makeBridge(t, fr2, bearer("synthetic-bearer"))
	wantRefusal(t, observe(b2), TransportSessionExpired, NotStarted)
	if got := strings.Join(fr2.methods(), ","); got != "initialize,notifications/initialized,tools/list,initialize,notifications/initialized,tools/list" {
		t.Fatalf("sent %s", got)
	}
}

// A call whose session the front no longer knows is sent once more, in a new session, with the
// callback asked again; anything but the front's exact unknown-session answer is not.
func TestACallIsResentOnlyForTheUnknownSession(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	var purposes []Purpose
	var mu sync.Mutex
	b := makeBridge(t, fr, func(_ context.Context, r CredentialRequest) (Credentials, error) {
		mu.Lock()
		defer mu.Unlock()
		purposes = append(purposes, r.Purpose)
		return Credentials{Bearer: fmt.Sprintf("synthetic-bearer-%d", len(purposes))}, nil
	})
	var expired atomic.Bool
	fr.on("call", func(s seen, w http.ResponseWriter) {
		if !expired.Swap(true) {
			fr.expire()
			reply(w, 404, map[string]any{"error": "no such session", "code": "transport_session_unknown"}, nil)
			return
		}
		fr.profile("call", s, w)
	})
	done := callThroughGate(t, b.Tools(), "query", `{"id":7}`, "")
	if done.err != nil {
		t.Fatalf("the resent call failed: %v", done.err)
	}
	if got := strings.Join(fr.methods(), ","); got != "initialize,notifications/initialized,tools/list,tools/call,initialize,notifications/initialized,tools/call" {
		t.Fatalf("sent %s", got)
	}
	want := []Purpose{PurposeInitialize, PurposeInitialized, PurposeList, PurposeCall, PurposeInitialize, PurposeInitialized, PurposeCall}
	if fmt.Sprint(purposes) != fmt.Sprint(want) {
		t.Fatalf("asked for %v", purposes)
	}
	seenBearers := map[string]bool{}
	for _, s := range fr.requests() {
		if seenBearers[s.header.Get("Authorization")] {
			t.Fatal("a bearer was sent twice: one was kept")
		}
		seenBearers[s.header.Get("Authorization")] = true
	}
}

// The callback is asked for every request, each request carries the bearer of its own answer, and
// the DELETE is asked for too.
func TestCredentialsAreAskedForEveryRequest(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	var asked []CredentialRequest
	b := makeBridge(t, fr, func(_ context.Context, r CredentialRequest) (Credentials, error) {
		asked = append(asked, r)
		return Credentials{Bearer: fmt.Sprintf("synthetic-bearer-%d", len(asked))}, nil
	})
	if err := observe(b); err != nil {
		t.Fatal(err)
	}
	if err := observe(b); err != nil {
		t.Fatal(err)
	}
	_ = b.Close()
	got := fr.requests()
	if len(asked) != len(got) || len(got) != 5 {
		t.Fatalf("asked %d times for %v", len(asked), fr.methods())
	}
	for i, s := range got {
		if want := fmt.Sprintf("Bearer synthetic-bearer-%d", i+1); s.header.Get("Authorization") != want {
			t.Fatalf("request %d carried %q", i, s.header.Get("Authorization"))
		}
	}
	if last := asked[len(asked)-1]; last.Purpose != PurposeEnd || last.Method != http.MethodDelete || got[len(got)-1].header.Get("Mcp-Session-Id") != "session-0001" {
		t.Fatalf("the end was %+v", last)
	}
}

// No credential reaches an error: a callback that fails or panics with it, a connection that fails,
// and a front that answers with it.
func TestNoCredentialInAnyError(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	failing := makeBridge(t, fr, func(context.Context, CredentialRequest) (Credentials, error) {
		return Credentials{}, errors.New("no token: " + canary)
	})
	err := observe(failing)
	wantRefusal(t, err, CredentialsUnavailable, NotStarted)
	noCanary(t, err)
	panicking := makeBridge(t, fr, func(context.Context, CredentialRequest) (Credentials, error) { panic(canary) })
	err = observe(panicking)
	wantRefusal(t, err, CredentialsUnavailable, NotStarted)
	noCanary(t, err)
	if len(fr.requests()) != 0 {
		t.Fatal("a request was sent without credentials")
	}
	fr.on("initialize", func(_ seen, w http.ResponseWriter) {
		reply(w, 401, map[string]any{"error": canary, "code": "unauthenticated"}, map[string]string{"Www-Authenticate": "Bearer " + canary})
	})
	err = observe(makeBridge(t, fr, bearer(canary)))
	wantRefusal(t, err, Unauthenticated, NotStarted)
	noCanary(t, err)
	// A connection that fails: net/http's own error, which names the URL, is never carried.
	closed := startFront(t, f, nil, "127.0.0.1")
	gone := makeBridge(t, closed, bearer(canary))
	closed.server.Close()
	err = observe(gone)
	wantRefusal(t, err, ConnectionFailed, Unknown)
	noCanary(t, err)
	if strings.Contains(err.Error(), closed.server.Listener.Addr().String()) {
		t.Fatal("the refusal names the endpoint")
	}
}

// The credentials print, encode and log as redacted under every verb.
func TestCredentialsPrintRedacted(t *testing.T) {
	proof, chain := canary, canary
	c := Credentials{Bearer: canary, Delegation: &Delegation{Authorization: "DPoP " + canary, Proof: &proof, Chain: &chain}}
	var logged bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logged, nil))
	logger.Info("credentials", "value", c, "delegation", *c.Delegation)
	encoded, _ := json.Marshal(map[string]any{"c": c, "p": &c, "d": c.Delegation})
	forms := []string{logged.String(), string(encoded), fmt.Sprintf("%v|%+v|%#v|%s|%q|%x|%d", c, c, c, c, c, c, c),
		fmt.Sprintf("%v|%+v|%#v", &c, *c.Delegation, c.Delegation), fmt.Sprint(struct{ C Credentials }{c}), fmt.Sprintf("%+v", []Credentials{c})}
	for _, form := range forms {
		if strings.Contains(form, canary) {
			t.Fatalf("the canary is in %q", form)
		}
	}
}

// The credential checks: the bounds and the forms a header can carry, the delegation only on a
// delegated call, and nothing of the callback kept.
func TestCredentialChecks(t *testing.T) {
	text := func(s string) *string { return &s }
	yes, no := true, false
	cases := []struct {
		name      string
		answer    Credentials
		delegated *bool
		code      Code
	}{
		{"an empty bearer", Credentials{}, nil, CredentialsMissing},
		{"a bearer at its bound", Credentials{Bearer: strings.Repeat("b", BearerBytes)}, nil, ""},
		{"a bearer over its bound", Credentials{Bearer: strings.Repeat("b", BearerBytes+1)}, nil, CredentialsMalformed},
		{"a bearer with a space", Credentials{Bearer: "a b"}, nil, CredentialsMalformed},
		{"a bearer with a line break", Credentials{Bearer: "a\r\nX-Other: 1"}, nil, CredentialsMalformed},
		{"a delegation on a listing is not sent", Credentials{Bearer: "b", Delegation: &Delegation{}}, nil, ""},
		{"a delegated call with none", Credentials{Bearer: "b"}, &yes, DelegationMissing},
		{"a delegation on a call not delegated", Credentials{Bearer: "b", Delegation: &Delegation{Authorization: "DPoP x"}}, &no, DelegationUnexpected},
		{"an empty authorization", Credentials{Bearer: "b", Delegation: &Delegation{}}, &yes, CredentialsMissing},
		{"an authorization at its bound with spaces inside", Credentials{Bearer: "b", Delegation: &Delegation{Authorization: "DPoP " + strings.Repeat("x", DelegationAuthorizationBytes-5)}}, &yes, ""},
		{"an authorization over its bound", Credentials{Bearer: "b", Delegation: &Delegation{Authorization: strings.Repeat("x", DelegationAuthorizationBytes+1)}}, &yes, CredentialsMalformed},
		{"an authorization with a leading space", Credentials{Bearer: "b", Delegation: &Delegation{Authorization: " DPoP x"}}, &yes, CredentialsMalformed},
		{"a proof at its bound", Credentials{Bearer: "b", Delegation: &Delegation{Authorization: "DPoP x", Proof: text(strings.Repeat("p", ProofBytes))}}, &yes, ""},
		{"a proof over its bound", Credentials{Bearer: "b", Delegation: &Delegation{Authorization: "DPoP x", Proof: text(strings.Repeat("p", ProofBytes+1))}}, &yes, CredentialsMalformed},
		{"an empty proof", Credentials{Bearer: "b", Delegation: &Delegation{Authorization: "DPoP x", Proof: text("")}}, &yes, CredentialsMalformed},
		{"a chain at its encoded bound", Credentials{Bearer: "b", Delegation: &Delegation{Authorization: "DPoP x", Chain: text(strings.Repeat("c", ChainEncodedBytes*3/4))}}, &yes, ""},
		{"a chain over its encoded bound", Credentials{Bearer: "b", Delegation: &Delegation{Authorization: "DPoP x", Chain: text(strings.Repeat("c", ChainEncodedBytes*3/4+1))}}, &yes, CredentialsMalformed},
		{"a chain that is not UTF-8", Credentials{Bearer: "b", Delegation: &Delegation{Authorization: "DPoP x", Chain: text("\xff")}}, &yes, CredentialsMalformed},
		{"an empty chain", Credentials{Bearer: "b", Delegation: &Delegation{Authorization: "DPoP x", Chain: text("")}}, &yes, CredentialsMalformed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			headers, err := credentialHeaders(context.Background(), func(context.Context, CredentialRequest) (Credentials, error) { return c.answer, nil }, CredentialRequest{}, c.delegated)
			if c.code == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				if c.delegated == nil && len(headers) != 1 {
					t.Fatalf("a request that is not a call carries %d credential headers", len(headers))
				}
				return
			}
			wantRefusal(t, err, c.code, NotStarted)
		})
	}
	// A context that ends before or while the callback runs is the callback overrunning.
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := credentialHeaders(ended, bearer("b"), CredentialRequest{}, nil)
	wantRefusal(t, err, CredentialsUnavailable, NotStarted)
	running, stop := context.WithCancel(context.Background())
	_, err = credentialHeaders(running, func(context.Context, CredentialRequest) (Credentials, error) {
		stop()
		return Credentials{Bearer: "b"}, nil
	}, CredentialRequest{}, nil)
	wantRefusal(t, err, CredentialsUnavailable, NotStarted)
}

// A missing or unusable pin refuses at make, before anything is sent or asked.
func TestThePinRefusesBeforeAnythingIsSent(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	asked := 0
	count := func(context.Context, CredentialRequest) (Credentials, error) {
		asked++
		return Credentials{Bearer: "b"}, nil
	}
	cases := []struct {
		name   string
		change func(*Pin)
		code   Code
	}{
		{"no trust", func(p *Pin) { p.Trust = nil }, DescriptorPinMissing},
		{"no descriptors", func(p *Pin) { p.Trust.Descriptors = nil }, DescriptorPinMissing},
		{"descriptors for another binding", func(p *Pin) {
			p.Trust.Descriptors = map[string]runcontext.GatewayDescriptorPin{"notes": p.Trust.Descriptors["tickets"]}
		}, DescriptorPinMissing},
		{"a binding with no name", func(p *Pin) { p.Approval.Binding = "@" + p.Approval.Binding }, DescriptorPinMissing},
		{"no approval", func(p *Pin) { p.Approval = nil }, PinMismatch},
		{"another digest", func(p *Pin) { p.Digest = "sha256:" + strings.Repeat("e", 64) }, PinMismatch},
		{"a run capture of another snapshot", func(p *Pin) {
			pin := p.Trust.Descriptors["tickets"]
			pin.Run.Snapshot = "sha256:" + strings.Repeat("e", 64)
			p.Trust.Descriptors["tickets"] = pin
		}, PinMismatch},
		{"snapshot bytes that do not read", func(p *Pin) { p.Snapshot = []byte("{}") }, PinMismatch},
		{"a trust with no key", func(p *Pin) { p.Trust.PublicKey = "" }, PinMismatch},
		{"no tools", func(p *Pin) { p.Tools = nil }, ToolNotPinned},
		{"a tool the snapshot does not hold", func(p *Pin) { p.Tools = []string{"other"} }, ToolNotPinned},
		{"a tool twice", func(p *Pin) { p.Tools = []string{"query", "query"} }, ToolNotPinned},
		{"a tool that proposes", func(p *Pin) { p.Tools = []string{"update"} }, ToolNotPinned},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pin := f.pin()
			c.change(&pin)
			_, err := New(Options{Endpoint: fr.url, Credentials: count, Source: Source{ID: "tickets", Trust: "connected"}, Pin: pin})
			wantRefusal(t, err, c.code, NotStarted)
		})
	}
	if asked != 0 || len(fr.requests()) != 0 {
		t.Fatalf("asked %d times, sent %d", asked, len(fr.requests()))
	}
	// The host changing its pin after make changes nothing the helper checked.
	pin := f.pin()
	b, err := New(Options{Endpoint: fr.url, Credentials: count, Source: Source{ID: "tickets", Trust: "connected"}, Pin: pin})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	entry := pin.Trust.Descriptors["tickets"]
	entry.Run.Statement = "sha256:" + strings.Repeat("e", 64)
	pin.Trust.Descriptors["tickets"] = entry
	pin.Approval.ToolTaxonomies["query"].Effect = "act"
	pin.Snapshot[0] = ' '
	if err := observe(b); err != nil {
		t.Fatalf("the host's later change reached the helper: %v", err)
	}
	if got := b.Source().GatewayReceipt.Descriptors["tickets"].Run.Statement; got != statement {
		t.Fatalf("the source carries the host's later statement %s", got)
	}
}

// The endpoint rule, with each bypass spelling of a loopback address refused for plain http.
func TestTheEndpointRule(t *testing.T) {
	f := newFixture(t)
	accepted := []string{"http://127.0.0.1:8080/mcp", "http://127.255.0.9/mcp", "http://[::1]:8080/mcp", "https://gateway.example/mcp", "https://gateway.example:8443/a/mcp", "https://[2001:db8::1]/mcp"}
	refused := []string{
		"http://localhost:8080/mcp", "http://LOCALHOST/mcp", "http://gateway.example/mcp", "http://10.0.0.1/mcp", "http://128.0.0.1/mcp",
		"http://127.1/mcp", "http://0x7f.0.0.1/mcp", "http://2130706433/mcp", "http://127.0.0.01/mcp", "http://127.256.0.1/mcp", "http://127.0.0.1./mcp",
		"http://[::ffff:127.0.0.1]/mcp", "http://[0:0:0:0:0:0:0:1]/mcp", "http://[::1%251]/mcp", "http://0.0.0.0/mcp", "http://127.0.0.1:99999/mcp", "http://127.0.0.1:/mcp",
		"HTTPS://gateway.example/mcp", "ftp://gateway.example/mcp", "ws://127.0.0.1/mcp", "https:gateway.example/mcp", "https:///mcp",
		"https://user@gateway.example/mcp", "https://user:pw@gateway.example/mcp", "https://@gateway.example/mcp",
		"https://gateway.example/mcp?x=1", "https://gateway.example/mcp?", "https://gateway.example/mcp#f", "https://gateway.example/mcp#",
		"https://gateway.example/ mcp", "https://gateway.example/mcp\n", "\thttps://gateway.example/mcp", "https://gateway.example\\mcp", "https://gateway.exaémple/mcp", "",
		// Go's own spellings: a zone in brackets, a percent-encoded host, an address in brackets that is not IPv6.
		"https://[fe80::1%25eth0]/mcp", "https://gateway%2eexample/mcp", "https://[127.0.0.1]/mcp", "http://[::1]:65536/mcp",
		"https://" + strings.Repeat("a", 2048) + "/mcp",
	}
	for _, endpoint := range accepted {
		if _, err := New(Options{Endpoint: endpoint, Credentials: bearer("b"), Source: Source{ID: "tickets", Trust: "connected"}, Pin: f.pin()}); err != nil {
			t.Errorf("%s refused: %v", endpoint, err)
		}
	}
	for _, endpoint := range refused {
		_, err := New(Options{Endpoint: endpoint, Credentials: bearer("b"), Source: Source{ID: "tickets", Trust: "connected"}, Pin: f.pin()})
		var r *Refusal
		if !errors.As(err, &r) || r.Code != EndpointRefused || r.Outcome != NotStarted {
			t.Errorf("%q: %v", endpoint, err)
		}
	}
}

// The callback is handed the endpoint text byte for byte; the request goes to its path with the dot
// segments resolved, as the TypeScript helper's does.
func TestTheCallbackIsHandedTheEndpointText(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	text := strings.Replace(fr.url, "/mcp", "/x/../mcp", 1)
	var urls []string
	b := makeBridge(t, fr, func(_ context.Context, r CredentialRequest) (Credentials, error) {
		urls = append(urls, r.URL)
		return Credentials{Bearer: "b"}, nil
	}, func(o *Options) { o.Endpoint = text })
	if err := observe(b); err != nil {
		t.Fatal(err)
	}
	for i, s := range fr.requests() {
		if s.path != "/mcp" || urls[i] != text {
			t.Fatalf("sent to %s, handed %s", s.path, urls[i])
		}
	}
}

type otherRoundTripper struct{ used atomic.Bool }

func (o *otherRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	o.used.Store(true)
	return nil, errors.New("not this one")
}

// The transport rule: the helper's own, or a copy of the host's *http.Transport that checks
// certificates, dials TLS through the platform and takes no proxy from the environment.
func TestTheTransportRule(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	proxyURL, _ := url.Parse("http://127.0.0.1:9")
	refusedTransports := map[string]http.RoundTripper{
		"another round tripper":          &otherRoundTripper{},
		"a nil transport":                (*http.Transport)(nil),
		"one that skips certificates":    &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
		"one that dials TLS itself":      &http.Transport{DialTLSContext: func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("x") }},
		"one with the old TLS dial":      &http.Transport{DialTLS: func(string, string) (net.Conn, error) { return nil, errors.New("x") }},
		"one with the environment proxy": &http.Transport{Proxy: http.ProxyFromEnvironment},
		"the default transport's copy":   http.DefaultTransport.(*http.Transport).Clone(),
		"the default transport":          http.DefaultTransport,
	}
	for name, transport := range refusedTransports {
		t.Run(name, func(t *testing.T) {
			_, err := New(Options{Endpoint: fr.url, Credentials: bearer("b"), Source: Source{ID: "tickets", Trust: "connected"}, Pin: f.pin(), Transport: transport})
			wantRefusal(t, err, TransportRefused, NotStarted)
		})
	}
	// A proxy the host names itself is its choice for an https endpoint; the default has none.
	if _, err := New(Options{Endpoint: "https://gateway.example/mcp", Credentials: bearer("b"), Source: Source{ID: "tickets", Trust: "connected"}, Pin: f.pin(), Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}); err != nil {
		t.Fatalf("a named proxy was refused for https: %v", err)
	}
	// For an http endpoint any proxy would receive the bearer and the delegation in clear: refused,
	// even one that answers no proxy.
	for name, proxy := range map[string]func(*http.Request) (*url.URL, error){
		"a named proxy":         http.ProxyURL(proxyURL),
		"one that answers none": func(*http.Request) (*url.URL, error) { return nil, nil },
	} {
		_, err := New(Options{Endpoint: fr.url, Credentials: bearer("b"), Source: Source{ID: "tickets", Trust: "connected"}, Pin: f.pin(), Transport: &http.Transport{Proxy: proxy}})
		if r := refusalOf(t, err); r.Code != TransportRefused || r.Outcome != NotStarted {
			t.Fatalf("%s for an http endpoint: %s %s", name, r.Code, r.Outcome)
		}
	}
	own := makeBridge(t, fr, bearer("b"))
	if own.transport.Proxy != nil || own.transport.TLSClientConfig != nil && own.transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("the helper's own transport takes a proxy or skips certificates")
	}
	// The host's transport is copied: a later change, and a protocol it registered, never reach a request.
	host := &http.Transport{}
	other := &otherRoundTripper{}
	host.RegisterProtocol("http", other)
	b := makeBridge(t, fr, bearer("b"), func(o *Options) { o.Transport = host })
	host.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	if b.transport == host || b.transport.TLSClientConfig == host.TLSClientConfig || b.transport.TLSClientConfig != nil && b.transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("the helper sends through the host's own value")
	}
	if err := observe(b); err != nil {
		t.Fatal(err)
	}
	if other.used.Load() {
		t.Fatal("a protocol the host registered carried a request")
	}
	// An observation bound outside its range is refused.
	for _, bound := range []time.Duration{-time.Second, time.Microsecond, ObservationTimeoutMax + time.Millisecond} {
		_, err := New(Options{Endpoint: fr.url, Credentials: bearer("b"), Source: Source{ID: "tickets", Trust: "connected"}, Pin: f.pin(), ObservationTimeout: bound})
		wantRefusal(t, err, TransportRefused, NotStarted)
	}
	_, err := New(Options{Endpoint: fr.url, Source: Source{ID: "tickets", Trust: "connected"}, Pin: f.pin()})
	wantRefusal(t, err, CredentialsUnavailable, NotStarted)
}

// A call outside the package's admitted gateway invocation is refused with nothing sent: called
// directly, or declared on a source that carries no gateway receipt.
func TestACallRunsOnlyThroughTheHelpersOwnDeclarations(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	b := makeBridge(t, fr, bearer("b"))
	tools := b.Tools()
	_, err := tools[0].Execute(context.Background(), json.RawMessage(`{"id":7}`))
	wantRefusal(t, err, NotAdmitted, NotStarted)
	// Lifted onto a source the package declares and runs, a gateway one or another, that carries no
	// gateway receipt: the package hands the call no gateway invocation, so the helper refuses it.
	for _, kind := range []string{"custom", "gateway"} {
		lifted := tools[0]
		lifted.Source = &runcontext.ToolSource{Kind: kind, ID: "elsewhere", Trust: "connected", Version: "1",
			VerifyReceipt:  func(context.Context, runcontext.ReceiptEvidence) (bool, error) { return true, nil },
			ToolListDigest: runcontext.ToolListDigest([]runcontext.ListedTool{{Name: lifted.Name, Description: lifted.Description, InputSchema: lifted.InputSchema, Taxonomy: lifted.Taxonomy}})}
		if kind == "gateway" {
			lifted.Source.GatewayScope = &runcontext.GatewayScope{Authority: "gateway:test", Source: "tickets/live"}
		}
		done := callThroughGate(t, []runcontext.HostTool{lifted}, "query", `{"id":7}`, "")
		if done.declared != nil || !done.ran || done.receiptSession != "" {
			t.Fatalf("%s: declared %v, ran %v, receipt session %q", kind, done.declared, done.ran, done.receiptSession)
		}
		wantRefusal(t, done.err, NotAdmitted, NotStarted)
	}
	// Declared as a host tool of its own: the package runs it with no gateway invocation.
	plain := tools[0]
	plain.Source = nil
	plain.Taxonomy = &runcontext.ToolTaxonomy{Operation: "read", Effect: "read"}
	declared, err := runcontext.DeclareSources([]runcontext.HostTool{plain}, nil)
	if err != nil {
		t.Fatal(err)
	}
	policy := runcontext.Defaults
	rows := []contract.ProvenanceSourceFigures{}
	gate := runcontext.NewSourceGate(declared, &policy, "marker", "json-schema", func() *[]contract.ProvenanceSourceFigures { return &rows }, nil)
	_, err = gate.Call(context.Background(), "query", json.RawMessage(`{"id":7}`), plain.Execute)
	wantRefusal(t, err, NotAdmitted, NotStarted)
	if len(fr.requests()) != 0 {
		t.Fatalf("sent %v", fr.methods())
	}
	// Through the helper's own declarations the package verifies the front's receipt and keeps it.
	done := callThroughGate(t, b.Tools(), "query", `{"id":7}`, "")
	if done.err != nil || done.gateErr != nil {
		t.Fatalf("the declared call: %v, %v", done.err, done.gateErr)
	}
	if got := string(done.gateResult.StructuredContent.JSON()); got != `{"id":7}` {
		t.Fatalf("the verified result is %s", got)
	}
}

// The front's result is returned as it sent it: member order and members the helper does not read.
func TestTheResultIsReturnedUntouched(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	const result = `{"structuredContent":{"z":1,"a":[true,null]},"content":[{"type":"text","text":"é"}],"extra":{"kept":"yes"}}`
	fr.on("call", func(s seen, w http.ResponseWriter) {
		reply(w, 200, `{"jsonrpc":"2.0","id":`+fmt.Sprint(s.id())+`,"result":`+result+`}`, nil)
	})
	b := makeBridge(t, fr, bearer("b"))
	if err := observe(b); err != nil {
		t.Fatal(err)
	}
	params, err := b.callParams("query", json.RawMessage(`{"id":7}`), "agent-synthetic")
	if err != nil {
		t.Fatal(err)
	}
	got, err := b.send(context.Background(), PurposeCall, "tools/call", params, CallAnswerBytes, &call{tool: "query"})
	if err != nil {
		t.Fatal(err)
	}
	if text := string(runcontext.ReadToolResult(got).JSON()); text != result {
		t.Fatalf("the result changed:\n%s", text)
	}
}

// A message over the front's bound, or arguments no JSON text carries here, refuse before anything is sent.
func TestARequestOverItsBoundIsNotSent(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	b := makeBridge(t, fr, bearer("b"))
	for _, args := range []string{`{"id":"` + strings.Repeat("x", MessageBytes) + `"}`, `{"id":"\ud800"}`, `{"id":`, "\xff"} {
		_, err := b.callParams("query", json.RawMessage(args), "agent-synthetic")
		wantRefusal(t, err, RequestTooLarge, NotStarted)
	}
	if len(fr.requests()) != 0 {
		t.Fatal("sent")
	}
	// An answer over its bound is refused, and an error body over its bound gives no front code.
	fr.on("initialize", func(_ seen, w http.ResponseWriter) {
		reply(w, 200, `{"jsonrpc":"2.0","id":1,"result":{"pad":"`+strings.Repeat("x", InitializeAnswerBytes)+`"}}`, nil)
	})
	wantRefusal(t, observe(b), AnswerTooLarge, Unknown)
	fr.on("initialize", func(_ seen, w http.ResponseWriter) {
		reply(w, 404, `{"code":"no_route","pad":"`+strings.Repeat("x", ErrorBytes)+`"}`, nil)
	})
	if r := wantRefusal(t, observe(b), RefusedByFront, NotStarted); r.FrontCode != "" {
		t.Fatalf("a front code was read past the bound: %s", r.FrontCode)
	}
}

// Cancellation and deadlines: a context that ended sends nothing; one that ends in flight is
// timeout with the outcome unknown; the observation bound ends a front that never answers; and one
// waiter giving up does not end the shared initialize for the others.
func TestCancellationAndDeadlines(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	b := makeBridge(t, fr, bearer("b"), func(o *Options) { o.ObservationTimeout = 200 * time.Millisecond })
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := b.CurrentDescriptorSnapshot(ended)
	wantRefusal(t, err, Timeout, NotStarted)
	if len(fr.requests()) != 0 {
		t.Fatal("sent under an ended context")
	}
	release := make(chan struct{})
	defer close(release)
	if err := observe(b); err != nil {
		t.Fatal(err)
	}
	fr.on("list", func(_ seen, _ http.ResponseWriter) { <-release })
	started := time.Now()
	wantRefusal(t, observe(b), Timeout, Unknown)
	if time.Since(started) > 5*time.Second {
		t.Fatal("the observation bound did not end the listing")
	}
	short, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	_, err = b.CurrentDescriptorSnapshot(short)
	wantRefusal(t, err, Timeout, Unknown)

	// The shared initialize: one waiter gives up, the other gets the session.
	slow := startFront(t, f, nil, "127.0.0.1")
	gate := make(chan struct{})
	slow.on("initialize", func(s seen, w http.ResponseWriter) {
		<-gate
		slow.profile("initialize", s, w)
	})
	shared := makeBridge(t, slow, bearer("b"))
	impatient, giveUp := context.WithCancel(context.Background())
	results := make(chan error, 2)
	go func() { _, err := shared.CurrentDescriptorSnapshot(impatient); results <- err }()
	go func() { results <- observe(shared) }()
	time.Sleep(50 * time.Millisecond)
	giveUp()
	time.Sleep(20 * time.Millisecond)
	close(gate)
	first, second := <-results, <-results
	if (first == nil) == (second == nil) {
		t.Fatalf("got %v and %v", first, second)
	}
	if n := slow.count("initialize"); n != 1 {
		t.Fatalf("%d initializes", n)
	}
}

func settledGoroutines(baseline int) int {
	n := runtime.NumGoroutine()
	for range 200 {
		if n = runtime.NumGoroutine(); n <= baseline {
			return n
		}
		time.Sleep(10 * time.Millisecond)
	}
	return n
}

// Close: the DELETE with its own credentials, every later call and observation refused with nothing
// sent, an observation in flight ended, and no goroutine of the helper left.
func TestClose(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	baseline := runtime.NumGoroutine()
	var purposes []Purpose
	var mu sync.Mutex
	b, err := New(Options{Endpoint: fr.url, Source: Source{ID: "tickets", Trust: "connected"}, Pin: f.pin(), Credentials: func(_ context.Context, r CredentialRequest) (Credentials, error) {
		mu.Lock()
		defer mu.Unlock()
		purposes = append(purposes, r.Purpose)
		return Credentials{Bearer: "b"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := observe(b); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	fr.on("list", func(_ seen, _ http.ResponseWriter) { <-release })
	inFlight := make(chan error, 1)
	go func() { inFlight <- observe(b) }()
	for fr.count("tools/list") < 2 {
		time.Sleep(5 * time.Millisecond)
	}
	closed := make(chan struct{})
	go func() { _ = b.Close(); close(closed) }()
	select {
	case err := <-inFlight:
		wantRefusal(t, err, Timeout, Unknown)
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not end the observation in flight")
	}
	<-closed
	close(release)
	_ = b.Close()
	sent := len(fr.requests())
	wantRefusal(t, observe(b), NotAdmitted, NotStarted)
	done := callThroughGate(t, b.Tools(), "query", `{"id":7}`, "")
	if done.ran {
		wantRefusal(t, done.err, NotAdmitted, NotStarted)
	}
	if len(fr.requests()) != sent {
		t.Fatalf("sent after Close: %v", fr.methods())
	}
	methods := fr.methods()
	if methods[len(methods)-1] != "DELETE" || purposes[len(purposes)-1] != PurposeEnd {
		t.Fatalf("the end was not sent: %v %v", methods, purposes)
	}
	fr.server.CloseClientConnections()
	if n := settledGoroutines(baseline); n > baseline {
		t.Fatalf("%d goroutines after Close, %d before", n, baseline)
	}

	// Close while the initialize is in flight waits for it and ends the session it opened, and nothing
	// outlives Close.
	stuck := startFront(t, f, nil, "127.0.0.1")
	hold := make(chan struct{})
	unhold := sync.OnceFunc(func() { close(hold) })
	defer unhold()
	stuck.on("initialize", func(s seen, w http.ResponseWriter) {
		<-hold
		stuck.profile("initialize", s, w)
	})
	baseline = runtime.NumGoroutine()
	waiting, err := New(Options{Endpoint: stuck.url, Source: Source{ID: "tickets", Trust: "connected"}, Pin: f.pin(), Credentials: bearer("b")})
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { result <- observe(waiting) }()
	for stuck.count("initialize") < 1 {
		time.Sleep(5 * time.Millisecond)
	}
	ended := make(chan struct{})
	go func() { _ = waiting.Close(); close(ended) }()
	if err := <-result; err == nil {
		t.Fatal("an observation passed while the helper was closing")
	}
	closingBegun(waiting)
	unhold()
	<-ended
	if got := strings.Join(stuck.methods(), ","); got != "initialize,DELETE" {
		t.Fatalf("sent %s", got)
	}
	stuck.server.CloseClientConnections()
	if n := settledGoroutines(baseline); n > baseline {
		t.Fatalf("%d goroutines after Close, %d before", n, baseline)
	}
}

// waitFor waits for a condition, failing the test where it does not hold within five seconds.
func waitFor(t *testing.T, what string, holds func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !holds() {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// closingBegun returns once Close has set the flag it sets first, with no sleep: Close sets it before
// it waits for anything.
func closingBegun(b *Bridge) {
	for {
		b.mu.Lock()
		closed := b.closed
		b.mu.Unlock()
		if closed {
			return
		}
		runtime.Gosched()
	}
}

// Close that begins while the front holds the initialize, or the notice after it: Close waits for it,
// sends no notice once it began, and ends the session the front opened, with the DELETE naming it.
// The front answers only after Close set its flag, as it would, or refusing the notice: the session
// it opened is ended either way.
func TestCloseDuringAnInitializeEndsTheSession(t *testing.T) {
	for _, held := range []string{"initialize", "initialized", "initialized refused"} {
		t.Run(held, func(t *testing.T) {
			kind, refuse := strings.CutSuffix(held, " refused")
			f := newFixture(t)
			fr := startFront(t, f, nil, "127.0.0.1")
			arrived, release := make(chan struct{}), make(chan struct{})
			unrelease := sync.OnceFunc(func() { close(release) })
			defer unrelease()
			fr.on(kind, func(s seen, w http.ResponseWriter) {
				close(arrived)
				<-release
				if refuse {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				fr.profile(kind, s, w)
			})
			var mu sync.Mutex
			var purposes []Purpose
			b := makeBridge(t, fr, func(_ context.Context, r CredentialRequest) (Credentials, error) {
				mu.Lock()
				defer mu.Unlock()
				purposes = append(purposes, r.Purpose)
				return Credentials{Bearer: "b"}, nil
			})
			observed := make(chan error, 1)
			go func() { observed <- observe(b) }()
			<-arrived
			ended := make(chan struct{})
			go func() { _ = b.Close(); close(ended) }()
			closingBegun(b)
			unrelease()
			<-ended
			if err := <-observed; err == nil {
				t.Fatal("an observation passed while the helper was closing")
			}
			want, asked := "initialize,DELETE", "initialize,end"
			if kind == "initialized" {
				want, asked = "initialize,notifications/initialized,DELETE", "initialize,initialized,end"
			}
			if got := strings.Join(fr.methods(), ","); got != want {
				t.Fatalf("sent %s", got)
			}
			mu.Lock()
			names := []string{}
			for _, purpose := range purposes {
				names = append(names, string(purpose))
			}
			mu.Unlock()
			if got := strings.Join(names, ","); got != asked {
				t.Fatalf("asked for %s", got)
			}
			sent := fr.requests()
			if got := sent[len(sent)-1].header.Get("Mcp-Session-Id"); got != "session-0001" {
				t.Fatalf("the DELETE named %q", got)
			}
			fr.mu.Lock()
			open := len(fr.sessions)
			fr.mu.Unlock()
			if open != 0 {
				t.Fatalf("%d sessions left open at the front", open)
			}
		})
	}
}

// Close waits for a call in flight, under its own context, and sends the DELETE only after it.
func TestCloseWaitsForACallInFlight(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	b := makeBridge(t, fr, bearer("b"))
	release := make(chan struct{})
	unrelease := sync.OnceFunc(func() { close(release) })
	defer unrelease()
	fr.on("call", func(s seen, w http.ResponseWriter) {
		<-release
		fr.profile("call", s, w)
	})
	tools := b.Tools()
	called := make(chan gated, 1)
	go func() { called <- callThroughGate(t, tools, "query", `{"id":7}`, "") }()
	waitFor(t, "the call", func() bool { return fr.count("tools/call") == 1 })
	closed := make(chan struct{})
	go func() { _ = b.Close(); close(closed) }()
	select {
	case <-closed:
		t.Fatal("Close returned while a call was in flight")
	case <-time.After(200 * time.Millisecond):
	}
	if n := fr.count("DELETE"); n != 0 {
		t.Fatal("the DELETE was sent while a call was in flight")
	}
	unrelease()
	done := <-called
	if done.err != nil || done.gateErr != nil {
		t.Fatalf("the call in flight: %v, %v", done.err, done.gateErr)
	}
	<-closed
	if got := strings.Join(fr.methods(), ","); got != "initialize,notifications/initialized,tools/list,tools/call,DELETE" {
		t.Fatalf("sent %s", got)
	}
}

// Two calls in flight that both meet the front's unknown-session answer share one re-initialize, and
// each is sent once more, in the new session, under the race detector.
func TestConcurrentCallsShareOneReinitialize(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	b := makeBridge(t, fr, bearer("b"))
	if err := observe(b); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	old := b.session
	b.mu.Unlock()
	const calls = 2
	arrived := make(chan struct{})
	var mu sync.Mutex
	met := 0
	fr.on("call", func(s seen, w http.ResponseWriter) {
		if s.header.Get("Mcp-Session-Id") != old {
			fr.profile("call", s, w)
			return
		}
		mu.Lock()
		if met++; met == calls {
			close(arrived)
		}
		mu.Unlock()
		select {
		case <-arrived:
		case <-time.After(5 * time.Second):
		}
		reply(w, 404, map[string]any{"error": "no such session", "code": "transport_session_unknown"}, nil)
	})
	// The re-initialize is held a moment, so a call that opened one of its own would be seen.
	fr.on("initialize", func(s seen, w http.ResponseWriter) {
		time.Sleep(100 * time.Millisecond)
		fr.profile("initialize", s, w)
	})
	results := make([]gated, calls)
	var wg sync.WaitGroup
	for i := range calls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = callThroughGate(t, b.Tools(), "query", `{"id":7}`, "")
		}()
	}
	wg.Wait()
	for _, done := range results {
		if done.err != nil || done.gateErr != nil {
			t.Fatalf("a resent call failed: %v, %v", done.err, done.gateErr)
		}
	}
	if n := fr.count("initialize"); n != 2 {
		t.Fatalf("%d initializes for one expiry", n)
	}
	sentIn := map[string][]string{}
	for _, s := range fr.requests() {
		if s.json["method"] == "tools/call" {
			sentIn[s.receiptSession()] = append(sentIn[s.receiptSession()], s.header.Get("Mcp-Session-Id"))
		}
	}
	if len(sentIn) != calls {
		t.Fatalf("calls sent: %v", sentIn)
	}
	for _, sessions := range sentIn {
		if len(sessions) != 2 || sessions[0] != old || sessions[1] == old || sessions[1] == "" {
			t.Fatalf("a call was sent in %v", sessions)
		}
	}
}

// A refusal met before the call's own message was sent, here the re-initialize after the front's
// unknown-session answer, is not-started whatever that initialize's outcome: the call did not run.
func TestARefusalBeforeTheCallsMessageIsNotStarted(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	b := makeBridge(t, fr, bearer("b"))
	var expired atomic.Bool
	fr.on("call", func(s seen, w http.ResponseWriter) {
		if !expired.Swap(true) {
			reply(w, 404, map[string]any{"error": "no such session", "code": "transport_session_unknown"}, nil)
			return
		}
		fr.profile("call", s, w)
	})
	fr.on("initialize", func(s seen, w http.ResponseWriter) {
		if expired.Load() {
			reply(w, 500, map[string]any{"error": "failed", "code": "internal"}, nil)
			return
		}
		fr.profile("initialize", s, w)
	})
	done := callThroughGate(t, b.Tools(), "query", `{"id":7}`, "")
	wantRefusal(t, done.err, MalformedAnswer, NotStarted)
	if got := strings.Join(fr.methods(), ","); got != "initialize,notifications/initialized,tools/list,tools/call,initialize" {
		t.Fatalf("sent %s", got)
	}
}

// The source and the tools are the approved snapshot's, and each is a new copy.
func TestTheDeclarations(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, []string{"query", "sibling"}, "127.0.0.1")
	b := makeBridge(t, fr, bearer("b"))
	tools := b.Tools()
	if len(tools) != 2 || tools[0].Name != "query" || tools[1].Name != "sibling" || tools[0].Description != "Reads one ticket." || string(tools[0].InputSchema) != querySchema || string(tools[1].InputSchema) != `{"type":"object"}` {
		t.Fatalf("the declarations: %+v", tools)
	}
	source := tools[0].Source
	if source.Kind != "gateway" || source.GatewayReceipt == nil || source.ToolListDigest != f.snapshot || !bytes.Equal(source.DescriptorSnapshot, f.bytes) || source != tools[1].Source {
		t.Fatalf("the source: %+v", source)
	}
	source.DescriptorSnapshot[0] = ' '
	tools[0].Taxonomy.Effect = "act"
	if again := b.Tools(); again[0].Source.DescriptorSnapshot[0] == ' ' || again[0].Taxonomy.Effect != "read-external" {
		t.Fatal("a change to one copy reached the helper")
	}
	if _, err := runcontext.DeclareSources(b.Tools(), nil); err != nil {
		t.Fatalf("the package refuses the declarations: %v", err)
	}
}

// numbered is a callback answering a new bearer for each request, with the purposes it was asked for.
func numbered() (CredentialsFunc, func() []Purpose) {
	var mu sync.Mutex
	var asked []Purpose
	return func(_ context.Context, r CredentialRequest) (Credentials, error) {
			mu.Lock()
			defer mu.Unlock()
			asked = append(asked, r.Purpose)
			return Credentials{Bearer: fmt.Sprintf("synthetic-bearer-%d", len(asked))}, nil
		}, func() []Purpose {
			mu.Lock()
			defer mu.Unlock()
			return append([]Purpose{}, asked...)
		}
}

func countOf(purposes []Purpose, p Purpose) int {
	n := 0
	for _, got := range purposes {
		if got == p {
			n++
		}
	}
	return n
}

func listings(fr *front) []seen {
	out := []seen{}
	for _, s := range fr.requests() {
		if s.json["method"] == "tools/list" {
			out = append(out, s)
		}
	}
	return out
}

type listFailure func(fr *front, s seen, w http.ResponseWriter)

// The passing failures of a first listing, with the refusal each gives when the second listing meets
// it too.
var passingFailures = []struct {
	name    string
	fail    listFailure
	code    Code
	outcome Outcome
}{
	{"a 503 that names the busy front", func(_ *front, _ seen, w http.ResponseWriter) {
		reply(w, 503, map[string]any{"error": "full", "code": "front_full"}, nil)
	}, Busy, NotStarted},
	{"a 503 with no code", func(_ *front, _ seen, w http.ResponseWriter) {
		reply(w, 503, map[string]any{"error": "unavailable"}, nil)
	}, MalformedAnswer, Unknown},
	{"a 429", func(_ *front, _ seen, w http.ResponseWriter) {
		reply(w, 429, map[string]any{"error": "slow down"}, nil)
	}, RefusedByFront, NotStarted},
	{"a 401", func(_ *front, _ seen, w http.ResponseWriter) {
		reply(w, 401, map[string]any{"error": "unauthenticated", "code": "unauthenticated"}, nil)
	}, Unauthenticated, NotStarted},
	{"a dropped connection", func(_ *front, _ seen, _ http.ResponseWriter) { panic(http.ErrAbortHandler) }, ConnectionFailed, Unknown},
}

// held is a listing the front does not answer until release is closed: before the front's cleanup.
func held(release <-chan struct{}) listFailure {
	return func(_ *front, _ seen, _ http.ResponseWriter) { <-release }
}

// A listing that fails for a passing reason is sent once more, with the callback asked again, and the
// second answer is the observation's (ADR-0034, note of 2026-12-28).
func TestAPassingFailureIsListedOnceMore(t *testing.T) {
	f := newFixture(t)
	cases := append([]struct {
		name    string
		fail    listFailure
		code    Code
		outcome Outcome
	}{}, passingFailures...)
	cases = append(cases, struct {
		name    string
		fail    listFailure
		code    Code
		outcome Outcome
	}{"a listing that does not answer within its share of the bound", nil, Timeout, Unknown})
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fail := c.fail
			if fail == nil {
				release := make(chan struct{})
				defer close(release)
				fail = held(release)
			}
			fr := startFront(t, f, nil, "127.0.0.1")
			var first atomic.Bool
			first.Store(true)
			fr.on("list", func(s seen, w http.ResponseWriter) {
				if first.Swap(false) {
					fail(fr, s, w)
					return
				}
				fr.profile("list", s, w)
			})
			credentials, asked := numbered()
			b := makeBridge(t, fr, credentials, func(o *Options) { o.ObservationTimeout = time.Second })
			got, err := b.CurrentDescriptorSnapshot(context.Background())
			if err != nil || !bytes.Equal(got, f.bytes) {
				t.Fatalf("got %d bytes, %v", len(got), err)
			}
			sent := listings(fr)
			if len(sent) != 2 || countOf(asked(), PurposeList) != 2 {
				t.Fatalf("%d listings, asked %v", len(sent), asked())
			}
			if sent[0].header.Get("Authorization") == sent[1].header.Get("Authorization") {
				t.Fatal("the second listing carries the first one's bearer")
			}
		})
	}
	t.Run("a passing listFailure of the initialize", func(t *testing.T) {
		fr := startFront(t, f, nil, "127.0.0.1")
		var first atomic.Bool
		first.Store(true)
		fr.on("initialize", func(s seen, w http.ResponseWriter) {
			if first.Swap(false) {
				reply(w, 503, map[string]any{"error": "full", "code": "sessions_full"}, nil)
				return
			}
			fr.profile("initialize", s, w)
		})
		credentials, asked := numbered()
		b := makeBridge(t, fr, credentials)
		if err := observe(b); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(fr.methods(), " "); got != "initialize initialize notifications/initialized tools/list" || countOf(asked(), PurposeInitialize) != 2 {
			t.Fatalf("sent %s, asked %v", got, asked())
		}
	})
	for _, c := range passingFailures {
		t.Run("twice: "+c.name, func(t *testing.T) {
			fr := startFront(t, f, nil, "127.0.0.1")
			fr.on("list", func(s seen, w http.ResponseWriter) { c.fail(fr, s, w) })
			b := makeBridge(t, fr, bearer("b"))
			wantRefusal(t, observe(b), c.code, c.outcome)
			if n := len(listings(fr)); n != 2 {
				t.Fatalf("%d listings", n)
			}
		})
	}
}

// A listFailure that is not a passing one is the observation's at once, with no second listing.
func TestAFinalFailureIsNotListedAgain(t *testing.T) {
	f := newFixture(t)
	cases := []struct {
		name string
		fail listFailure
		code Code
	}{
		{"a 403", func(_ *front, _ seen, w http.ResponseWriter) {
			reply(w, 403, map[string]any{"error": "forbidden", "code": "forbidden"}, nil)
		}, Forbidden},
		{"another 4xx", func(_ *front, _ seen, w http.ResponseWriter) {
			reply(w, 400, map[string]any{"error": "bad request"}, nil)
		}, RefusedByFront},
		{"a 404 that is not the unknown-session answer", func(_ *front, _ seen, w http.ResponseWriter) {
			reply(w, 404, map[string]any{"error": "not found", "code": "not_found"}, nil)
		}, RefusedByFront},
		{"a 500", func(_ *front, _ seen, w http.ResponseWriter) { reply(w, 500, map[string]any{"error": "failed"}, nil) }, MalformedAnswer},
		{"a redirect to the same endpoint", func(_ *front, _ seen, w http.ResponseWriter) {
			w.Header().Set("Location", "/mcp")
			w.WriteHeader(307)
		}, Redirected},
		{"a listing that is not JSON", func(_ *front, _ seen, w http.ResponseWriter) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("tools"))
		}, MalformedAnswer},
		{"a JSON-RPC error", func(_ *front, s seen, w http.ResponseWriter) {
			reply(w, 200, map[string]any{"jsonrpc": "2.0", "id": s.id(), "error": map[string]any{"code": -32602, "message": "invalid"}}, nil)
		}, RPCError},
		{"a listing that names another snapshot", func(fr *front, s seen, w http.ResponseWriter) {
			tool := fr.fixture.listed("query")
			tool["_meta"].(map[string]any)[snapshotMeta] = "sha256:" + strings.Repeat("c1", 32)
			reply(w, 200, rpc(s, map[string]any{"tools": []any{tool}}), nil)
		}, SnapshotChanged},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fr := startFront(t, f, nil, "127.0.0.1")
			fr.on("list", func(s seen, w http.ResponseWriter) { c.fail(fr, s, w) })
			b := makeBridge(t, fr, bearer("b"))
			if r := refusalOf(t, observe(b)); r.Code != c.code {
				t.Fatalf("got %s, want %s", r.Code, c.code)
			}
			if n := len(listings(fr)); n != 1 {
				t.Fatalf("%d listings", n)
			}
		})
	}
	t.Run("the caller's context ended", func(t *testing.T) {
		fr := startFront(t, f, nil, "127.0.0.1")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		fr.on("list", func(_ seen, w http.ResponseWriter) {
			cancel()
			reply(w, 503, map[string]any{"error": "unavailable"}, nil)
		})
		b := makeBridge(t, fr, bearer("b"))
		if _, err := b.CurrentDescriptorSnapshot(ctx); err == nil {
			t.Fatal("observed")
		}
		if n := len(listings(fr)); n != 1 {
			t.Fatalf("%d listings", n)
		}
	})
}

// The second answer is compared with the pin as a first would be: a changed listing is refused.
func TestTheSecondListingIsComparedAsAFirst(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	fr.on("list", func(s seen, w http.ResponseWriter) {
		if len(listings(fr)) == 1 {
			reply(w, 503, map[string]any{"error": "unavailable"}, nil)
			return
		}
		tool := fr.fixture.listed("query")
		tool["_meta"].(map[string]any)["effect"] = "act"
		reply(w, 200, rpc(s, map[string]any{"tools": []any{tool}}), nil)
	})
	b := makeBridge(t, fr, bearer("b"))
	wantRefusal(t, observe(b), TaxonomyChanged, NotStarted)
	if n := len(listings(fr)); n != 2 {
		t.Fatalf("%d listings", n)
	}
}

// The one resend after an unknown session is the observation's second listing: no third is sent.
func TestTheResendIsTheSecondListing(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	b := makeBridge(t, fr, bearer("b"))
	if err := observe(b); err != nil {
		t.Fatal(err)
	}
	fr.expire()
	fr.on("list", func(s seen, w http.ResponseWriter) {
		if len(listings(fr)) == 2 {
			fr.profile("list", s, w)
			return
		}
		reply(w, 503, map[string]any{"error": "unavailable"}, nil)
	})
	wantRefusal(t, observe(b), MalformedAnswer, Unknown)
	if n := len(listings(fr)); n != 3 {
		t.Fatalf("%d listings", n)
	}
	// A passing listFailure first, then the unknown session: refused as after the one resend.
	second := startFront(t, f, nil, "127.0.0.1")
	made := makeBridge(t, second, bearer("b"))
	if err := observe(made); err != nil {
		t.Fatal(err)
	}
	second.on("list", func(s seen, w http.ResponseWriter) {
		if len(listings(second)) == 2 {
			second.expire()
			reply(w, 503, map[string]any{"error": "unavailable"}, nil)
			return
		}
		second.profile("list", s, w)
	})
	wantRefusal(t, observe(made), TransportSessionExpired, NotStarted)
	if n := len(listings(second)); n != 3 {
		t.Fatalf("%d listings", n)
	}
}

// The two listings share the observation's one bound: the first has half, the second what is left.
func TestTheTwoListingsShareOneBound(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	release := make(chan struct{})
	defer close(release)
	hold := held(release)
	fr.on("list", func(s seen, w http.ResponseWriter) { hold(fr, s, w) })
	b := makeBridge(t, fr, bearer("b"), func(o *Options) { o.ObservationTimeout = time.Second })
	started := time.Now()
	err := observe(b)
	took := time.Since(started)
	wantRefusal(t, err, Timeout, Unknown)
	if n := len(listings(fr)); n != 2 {
		t.Fatalf("%d listings", n)
	}
	if took < 950*time.Millisecond || took >= 1400*time.Millisecond {
		t.Fatalf("the observation took %v under a bound of 1s", took)
	}
}

// The wait a front names is honoured up to the cap; where it would leave the second listing no time,
// the first listFailure is the observation's at once.
func TestTheNamedWait(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	var mu sync.Mutex
	var at []time.Time
	fr.on("list", func(s seen, w http.ResponseWriter) {
		mu.Lock()
		at = append(at, time.Now())
		n := len(at)
		mu.Unlock()
		if n == 1 {
			reply(w, 503, map[string]any{"error": "unavailable"}, map[string]string{"Retry-After": "3600"})
			return
		}
		fr.profile("list", s, w)
	})
	b := makeBridge(t, fr, bearer("b"), func(o *Options) { o.ObservationTimeout = 5 * time.Second })
	if err := observe(b); err != nil {
		t.Fatal(err)
	}
	if gap := at[1].Sub(at[0]); gap < 950*time.Millisecond || gap >= 2500*time.Millisecond {
		t.Fatalf("waited %v", gap)
	}
	short := startFront(t, f, nil, "127.0.0.1")
	short.on("list", func(_ seen, w http.ResponseWriter) {
		reply(w, 503, map[string]any{"error": "unavailable"}, map[string]string{"Retry-After": "1"})
	})
	made := makeBridge(t, short, bearer("b"), func(o *Options) { o.ObservationTimeout = 900 * time.Millisecond })
	started := time.Now()
	wantRefusal(t, observe(made), MalformedAnswer, Unknown)
	if took := time.Since(started); took >= 800*time.Millisecond {
		t.Fatalf("gave up after %v", took)
	}
	if n := len(listings(short)); n != 1 {
		t.Fatalf("%d listings", n)
	}
}

// Close during the wait ends it at once, and nothing is sent after close but the DELETE.
func TestCloseEndsTheWait(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	fr.on("list", func(_ seen, w http.ResponseWriter) {
		reply(w, 503, map[string]any{"error": "unavailable"}, map[string]string{"Retry-After": "1"})
	})
	credentials, asked := numbered()
	b := makeBridge(t, fr, credentials)
	waiting := make(chan time.Duration, 1)
	b.paused = func(d time.Duration) { waiting <- d }
	started := time.Now()
	done := make(chan error, 1)
	go func() { done <- observe(b) }()
	if d := <-waiting; d != time.Second {
		t.Fatalf("waits %v", d)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	wantRefusal(t, <-done, MalformedAnswer, Unknown)
	if took := time.Since(started); took >= 900*time.Millisecond {
		t.Fatalf("the observation ended after %v", took)
	}
	if n := len(listings(fr)); n != 1 || countOf(asked(), PurposeList) != 1 {
		t.Fatalf("%d listings, asked %v", n, asked())
	}
	if methods := fr.methods(); methods[len(methods)-1] != "DELETE" {
		t.Fatalf("sent %v", methods)
	}
}

// Through the package: one passing listFailure of a listing keeps the source, and two end it for the run.
func TestAPassingFailureKeepsTheSourceAndTwoEndIt(t *testing.T) {
	f := newFixture(t)
	fr := startFront(t, f, nil, "127.0.0.1")
	b := makeBridge(t, fr, bearer("b"))
	declared, err := runcontext.DeclareSources(b.Tools(), nil)
	if err != nil {
		t.Fatal(err)
	}
	offered := declared.HostTools[0]
	rows := []contract.ProvenanceSourceFigures{}
	policy := runcontext.Defaults
	gate := runcontext.NewSourceGate(declared, &policy, "marker", "json-schema", func() *[]contract.ProvenanceSourceFigures { return &rows }, nil)
	call := func() error {
		_, err := gate.Call(context.Background(), offered.Name, json.RawMessage(`{"id":7}`), offered.Execute)
		return err
	}
	var failures atomic.Int32
	failures.Store(1)
	fr.on("list", func(s seen, w http.ResponseWriter) {
		if failures.Add(-1) >= 0 {
			reply(w, 503, map[string]any{"error": "unavailable"}, nil)
			return
		}
		fr.profile("list", s, w)
	})
	if err := call(); err != nil {
		t.Fatalf("one passing listFailure ended the call: %v", err)
	}
	failures.Store(2)
	if err := call(); err == nil {
		t.Fatal("two failed listings did not end the call")
	}
	if n := len(listings(fr)); n != 4 {
		t.Fatalf("%d listings", n)
	}
	// The front lists as served again; the source stays refused for the run, and no call is sent.
	fr.on("list", nil)
	if err := call(); err == nil {
		t.Fatal("the source was not refused for the run")
	}
	if n := fr.count("tools/call"); n != 1 {
		t.Fatalf("%d calls", n)
	}
}
