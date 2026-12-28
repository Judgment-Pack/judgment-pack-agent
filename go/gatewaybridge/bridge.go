package gatewaybridge

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/contract"
)

// Version is the helper's version, the one its module releases at, in lockstep with the harness.
const Version = "0.20.0"

// ClientName is the name the helper gives the front on initialize.
const ClientName = "judgment-pack-gateway-bridge"

// The answer bounds (ADR-0034 §6) and the observation bound.
const (
	// CallAnswerBytes is four receipt envelopes' bound, the bound the package's verifier reads
	// within, plus the JSON-RPC wrapper.
	CallAnswerBytes = 4*runcontext.GatewayReceiptEnvelopeBytes + (4 << 10)
	// ListAnswerBytes is the front's listing bound plus the wrapper.
	ListAnswerBytes       = (8 << 20) + (64 << 10)
	InitializeAnswerBytes = 64 << 10
	ObservationTimeout    = 10 * time.Second
	ObservationTimeoutMax = 30 * time.Second
)

const (
	sessionMeta   = "io.judgment-pack/session"
	snapshotMeta  = "io.judgment-pack/descriptorSnapshot"
	statementMeta = "io.judgment-pack/descriptorStatement"
	expiredCode   = "transport_session_unknown"
	notServed     = "descriptor-snapshot-not-served"
	// retryWait is the longest wait a front's Retry-After is honoured for between an observation's
	// two listings.
	retryWait = time.Second
	// widestID is the widest id the helper draws, so a message checked once is within the bound
	// whatever id it is sent under.
	widestID = 9007199254740991
)

// The front's codes for an overload where it forwarded nothing (ADR-0034 §6): read as busy at the
// transport only under its own 503; as a tool error, the overload ones only with no status and
// outcome overload, the unsent ones only with the front's own status 503 (the gateway's go/mcp.go).
var (
	busyCodes     = map[string]bool{"front_full": true, "admission_closed": true, "sessions_full": true, "front_identity_unavailable": true, "front_dial_refused": true}
	overloadCodes = map[string]bool{"front_full": true, "admission_closed": true}
	unsentCodes   = map[string]bool{"front_identity_unavailable": true, "front_dial_refused": true}
	sessionID     = regexp.MustCompile(`^[!-~]{1,256}$`)
	waitSeconds   = regexp.MustCompile(`^[0-9]{1,9}$`)
)

// Pin is what the person approved, as the host gives it to the helper.
type Pin struct {
	// Snapshot is the snapshot's canonical bytes.
	Snapshot []byte
	// Digest is their approved digest.
	Digest string
	// Approval is the independently approved context.
	Approval *runcontext.DescriptorApproval
	// Trust is the receipt trust, with a descriptor pin for the approved binding (Descriptors).
	Trust *runcontext.GatewayReceiptTrust
	// Tools are the tools the host authorizes, a subset of the snapshot's, each named as the
	// snapshot names it.
	Tools []string
}

// Source holds the members of the source record the host names; the helper adds the rest.
type Source struct {
	ID           string
	Trust        string
	Version      string
	Identity     *contract.ToolOfferIdentity
	GatewayScope *runcontext.GatewayScope
}

// Options makes one helper.
type Options struct {
	// Endpoint is the front's endpoint: https, or http to a literal loopback address. Kept as written.
	Endpoint string
	// Credentials is asked once for every HTTP request.
	Credentials CredentialsFunc
	Source      Source
	Pin         Pin
	// Transport is nil, for the helper's own, or an *http.Transport the helper copies; anything else
	// is refused.
	Transport http.RoundTripper
	// ObservationTimeout bounds one observation and an initialize: ObservationTimeout where zero, at
	// most ObservationTimeoutMax.
	ObservationTimeout time.Duration
}

type pinned struct {
	bytes    []byte
	digest   string
	snapshot runcontext.DescriptorSnapshot
	approval runcontext.DescriptorApproval
	trust    runcontext.GatewayReceiptTrust
	run      runcontext.GatewayDescriptorPair
	names    []string
	tools    map[string]*runcontext.ToolTaxonomy
	schemas  map[string]json.RawMessage
}

// opening is one initialize, shared by every request that waits for a session.
type opening struct {
	done    chan struct{}
	session string
	err     error
}

// call is what a call adds to its requests.
type call struct {
	tool      string
	callID    string
	delegated bool
}

// Bridge is a client of a gateway's MCP front for one run, or one principal. Its declarations are
// the only way to run a call: it has no executor of its own for a host to declare elsewhere
// (ADR-0034 §5).
type Bridge struct {
	endpoint    endpoint
	credentials CredentialsFunc
	pin         *pinned
	source      Source
	timeout     time.Duration
	transport   *http.Transport
	client      *http.Client

	mu      sync.Mutex
	session string
	opening *opening
	closed  bool
	id      int64
	// work is the initialize in flight and every observation and call admitted before Close, which
	// Close waits for; cancels are the observations', which Close ends.
	work      sync.WaitGroup
	cancels   map[int64]context.CancelFunc
	nextWork  int64
	closeOnce sync.Once
	// paused, where set, is told when an observation begins its wait before the second listing:
	// for the helper's own tests only.
	paused func(time.Duration)
}

// New makes the helper. Nothing is sent: the transport, the endpoint, the pin and the tools are
// checked here, and the first request goes out at the first observation or call.
func New(options Options) (*Bridge, error) {
	transport, err := readTransport(options.Transport)
	if err != nil {
		return nil, err
	}
	target, err := readEndpoint(options.Endpoint)
	if err != nil {
		return nil, err
	}
	if err := readProxy(transport, target); err != nil {
		return nil, err
	}
	pin, err := readPin(options.Pin)
	if err != nil {
		return nil, err
	}
	if options.Credentials == nil {
		return nil, refusal(CredentialsUnavailable, NotStarted)
	}
	timeout := options.ObservationTimeout
	if timeout == 0 {
		timeout = ObservationTimeout
	}
	if timeout < time.Millisecond || timeout > ObservationTimeoutMax {
		return nil, refusal(TransportRefused, NotStarted)
	}
	return &Bridge{
		endpoint: target, credentials: options.Credentials, pin: pin, source: copySource(options.Source), timeout: timeout,
		transport: transport, client: client(transport), cancels: map[int64]context.CancelFunc{},
	}, nil
}

// readPin is the make-time checks of the pin (ADR-0034 §4, 1): any failure refuses before a session
// starts.
func readPin(pin Pin) (*pinned, error) {
	if pin.Trust == nil {
		return nil, refusal(DescriptorPinMissing, NotStarted)
	}
	if pin.Approval == nil {
		return nil, refusal(PinMismatch, NotStarted)
	}
	trust := copyTrust(pin.Trust)
	approval := copyApproval(pin.Approval)
	bytes := append([]byte{}, pin.Snapshot...)
	snapshot, err := runcontext.ReadDescriptorSnapshot(bytes)
	if err != nil {
		return nil, refusal(PinMismatch, NotStarted)
	}
	digest, err := runcontext.DescriptorSnapshotDigest(bytes)
	if err != nil {
		return nil, refusal(PinMismatch, NotStarted)
	}
	binding := ""
	if at := strings.IndexByte(approval.Binding, '@'); at > 0 {
		binding = approval.Binding[:at]
	}
	entry, ok := trust.Descriptors[binding]
	if binding == "" || !ok {
		return nil, refusal(DescriptorPinMissing, NotStarted)
	}
	run := entry.Run
	// The listing names the pinned digest and the receipt the run capture's: one snapshot, or no
	// call could pass both.
	if runcontext.GatewayTrustProblem(&trust) != "" || digest != pin.Digest || runcontext.DescriptorApprovalProblem(snapshot, &approval, "", nil) != "" || run.Snapshot != digest {
		return nil, refusal(PinMismatch, NotStarted)
	}
	if len(pin.Tools) == 0 {
		return nil, refusal(ToolNotPinned, NotStarted)
	}
	out := &pinned{bytes: bytes, digest: digest, snapshot: snapshot, approval: approval, trust: trust, run: run,
		tools: map[string]*runcontext.ToolTaxonomy{}, schemas: map[string]json.RawMessage{}}
	for _, name := range pin.Tools {
		_, listed := snapshot.Tools[name]
		taxonomy := approval.ToolTaxonomies[name]
		if out.tools[name] != nil || !listed || taxonomy == nil {
			return nil, refusal(ToolNotPinned, NotStarted)
		}
		if taxonomy.Effect != "read-external" {
			return nil, refusal(ToolNotPinned, NotStarted)
		}
		if runcontext.DescriptorApprovalProblem(snapshot, &approval, name, taxonomy) != "" {
			return nil, refusal(PinMismatch, NotStarted)
		}
		schema, err := inputSchema(snapshot, name)
		if err != nil {
			return nil, err
		}
		out.names = append(out.names, name)
		out.tools[name] = copyTaxonomy(taxonomy)
		out.schemas[name] = schema
	}
	return out, nil
}

// inputSchema is the input schema the snapshot holds for a tool, as JSON.stringify writes it, or an
// open object.
func inputSchema(snapshot runcontext.DescriptorSnapshot, tool string) (json.RawMessage, error) {
	text := snapshot.Tools[tool].InputSchemaText
	if text == nil {
		return json.RawMessage(`{"type":"object"}`), nil
	}
	schema := strictJSON([]byte(*text))
	if !schema.IsObject() {
		return nil, refusal(PinMismatch, NotStarted)
	}
	return json.RawMessage(schema.JSON()), nil
}

// Source is the source the host declares on each tool: kind gateway, the approved snapshot, its
// observer and the trust. Each call returns a new copy.
func (b *Bridge) Source() *runcontext.ToolSource {
	pin := b.pin
	trust := copyTrust(&pin.trust)
	approval := copyApproval(&pin.approval)
	given := copySource(b.source)
	return &runcontext.ToolSource{
		Kind: "gateway", ID: given.ID, Trust: given.Trust, Version: given.Version, Identity: given.Identity, GatewayScope: given.GatewayScope,
		ToolListDigest:            pin.digest,
		DescriptorSnapshot:        append([]byte{}, pin.bytes...),
		DescriptorApproval:        &approval,
		GatewayReceipt:            &trust,
		CurrentDescriptorSnapshot: b.CurrentDescriptorSnapshot,
	}
}

// Tools is one host tool for each authorized tool, named, described and classed as the approved
// snapshot holds it, each declared on one new copy of Source, which carries GatewayReceipt.
func (b *Bridge) Tools() []runcontext.HostTool {
	source := b.Source()
	tools := make([]runcontext.HostTool, 0, len(b.pin.names))
	for _, name := range b.pin.names {
		description := ""
		if text := b.pin.snapshot.Tools[name].Description; text != nil {
			description = *text
		}
		tools = append(tools, runcontext.HostTool{
			Name: name, Description: description, InputSchema: append(json.RawMessage{}, b.pin.schemas[name]...),
			Taxonomy: copyTaxonomy(b.pin.tools[name]), Source: source, Execute: b.executor(name),
		})
	}
	return tools
}

// begin admits one observation or call before Close, or refuses it once the helper is closed.
func (b *Bridge) begin(cancel context.CancelFunc) (int64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return 0, refusal(NotAdmitted, NotStarted)
	}
	b.work.Add(1)
	b.nextWork++
	if cancel != nil {
		b.cancels[b.nextWork] = cancel
	}
	return b.nextWork, nil
}

func (b *Bridge) end(id int64) {
	b.mu.Lock()
	delete(b.cancels, id)
	b.mu.Unlock()
	b.work.Done()
}

// message is a request's params checked against the front's bound before anything is sent.
func message(method, params string) error {
	if len(frame(widestID, method, params)) > MessageBytes {
		return refusal(RequestTooLarge, NotStarted)
	}
	return nil
}

func frame(id int64, method, params string) string {
	return `{"jsonrpc":"2.0","id":` + strconv.FormatInt(id, 10) + `,"method":` + runcontext.QuoteJSON(method) + `,"params":` + params + `}`
}

// post sends one request under a new id, or a notification (method ""): the callback asked for it,
// its answer read within limit. It returns the id it drew, 0 for a notification.
func (b *Bridge) post(ctx context.Context, purpose Purpose, session, method, params string, limit int64, c *call) (answer, int64, error) {
	request := CredentialRequest{Purpose: purpose, URL: b.endpoint.text, Method: http.MethodPost}
	var delegated *bool
	if c != nil {
		request.Tool, request.CallID = c.tool, c.callID
		delegated = &c.delegated
	}
	headers, err := credentialHeaders(ctx, b.credentials, request, delegated)
	if err != nil {
		return answer{}, 0, err
	}
	headers = append(headers, header{"Content-Type", "application/json"}, header{"Accept", "application/json"}, header{"Mcp-Protocol-Version", ProtocolVersion})
	if session != "" {
		headers = append(headers, header{"Mcp-Session-Id", session})
	}
	var id int64
	body := `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	if method != "" {
		b.mu.Lock()
		b.id++
		id = b.id
		b.mu.Unlock()
		body = frame(id, method, params)
	}
	got, why := b.exchange(ctx, http.MethodPost, headers, []byte(body), limit)
	switch why {
	case 0:
		return got, id, nil
	case notSent:
		return answer{}, 0, refusal(Timeout, NotStarted)
	case redirected:
		return answer{}, 0, refusal(Redirected, NotStarted)
	case aborted:
		return answer{}, 0, refusal(Timeout, Unknown)
	default:
		return answer{}, 0, refusal(ConnectionFailed, Unknown)
	}
}

func integer(v *runcontext.Value) bool {
	if v == nil || v.Kind() != runcontext.KindNumber {
		return false
	}
	n := v.Num()
	return !math.IsInf(n, 0) && n == math.Trunc(n)
}

// namedWait is the wait an answer names in Retry-After, as whole seconds, within the cap; a date or
// any other form names none.
func namedWait(a answer) time.Duration {
	if !waitSeconds.MatchString(a.retryAfter) {
		return 0
	}
	seconds, _ := strconv.Atoi(a.retryAfter)
	return min(time.Duration(seconds)*time.Second, retryWait)
}

// refused is the refusal an answer's status other than 200 gives.
func refused(purpose Purpose, a answer) *Refusal {
	code, text := frontCode(a)
	var front any
	if text {
		front = code
	}
	switch {
	case a.status == 401:
		outcome := NotStarted
		if purpose == PurposeCall {
			outcome = Refused
		}
		return refusalWith(Unauthenticated, outcome, front)
	case a.status == 403:
		return refusalWith(Forbidden, NotStarted, front)
	case a.status >= 400 && a.status < 500:
		return refusalWith(RefusedByFront, NotStarted, front)
	case a.status == 503 && text && busyCodes[code]:
		return refusalWith(Busy, NotStarted, front)
	}
	return refusal(MalformedAnswer, Unknown)
}

// result is the answer's JSON-RPC result, or the refusal its status, framing or error names. id 0
// matches no answer.
func result(purpose Purpose, a answer, id int64) (*runcontext.Value, error) {
	if a.status != 200 {
		r := refused(purpose, a)
		if a.status == 401 || a.status == 429 || a.status == 503 {
			r.passing, r.wait = true, namedWait(a)
		}
		return nil, r
	}
	if !a.json {
		return nil, refusal(MalformedAnswer, Unknown)
	}
	if a.tooLarge {
		return nil, refusal(AnswerTooLarge, Unknown)
	}
	value := strictJSON(a.body)
	if !value.IsObject() || !value.Get("jsonrpc").IsString() || value.Get("jsonrpc").Str() != "2.0" {
		return nil, refusal(MalformedAnswer, Unknown)
	}
	if got := value.Get("id"); id == 0 || got == nil || got.Kind() != runcontext.KindNumber || got.Num() != float64(id) {
		return nil, refusal(MalformedAnswer, Unknown)
	}
	hasResult, hasError := value.Has("result"), value.Has("error")
	if len(value.Keys()) != 3 || hasResult == hasError {
		return nil, refusal(MalformedAnswer, Unknown)
	}
	if hasError {
		failed := value.Get("error")
		if !failed.IsObject() || !integer(failed.Get("code")) || !failed.Get("message").IsString() {
			return nil, refusal(MalformedAnswer, Unknown)
		}
		return nil, refusal(RPCError, NotStarted)
	}
	if !value.Get("result").IsObject() {
		return nil, refusal(MalformedAnswer, Unknown)
	}
	return value.Get("result"), nil
}

// open is initialize and its notifications/initialized, under the helper's own bound; one at a time,
// shared by every waiter. It runs on a goroutine of its own, which Close waits for.
func (b *Bridge) open() (*opening, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, refusal(NotAdmitted, NotStarted)
	}
	if b.opening == nil {
		o := &opening{done: make(chan struct{})}
		b.opening = o
		b.work.Add(1)
		go b.initialize(o)
	}
	return b.opening, nil
}

// initialize runs under the helper's own bound only, never ended by Close: Close waits for it and
// ends the session the front opened (ADR-0034 §2).
func (b *Bridge) initialize(o *opening) {
	defer b.work.Done()
	ctx, cancel := context.WithTimeout(context.Background(), b.timeout)
	session, err := b.handshake(ctx)
	cancel()
	b.mu.Lock()
	b.opening = nil
	if session != "" && (err == nil || b.closed) {
		// The session is kept even when Close began meanwhile: Close reads it after this goroutine
		// ends and sends the DELETE for it. The waiters are refused.
		b.session = session
	}
	if b.closed {
		session, err = "", refusal(NotAdmitted, NotStarted)
	} else if err != nil {
		session = ""
	}
	o.session, o.err = session, err
	b.mu.Unlock()
	close(o.done)
}

// handshake is the initialize and its notice. Once the initialize's answer is read it returns the
// session the front opened, with the error of what followed; once the helper is closed the notice
// is not sent.
func (b *Bridge) handshake(ctx context.Context) (string, error) {
	params := `{"protocolVersion":` + runcontext.QuoteJSON(ProtocolVersion) + `,"capabilities":{},"clientInfo":{"name":` + runcontext.QuoteJSON(ClientName) + `,"version":` + runcontext.QuoteJSON(Version) + `}}`
	if err := message("initialize", params); err != nil {
		return "", err
	}
	got, id, err := b.post(ctx, PurposeInitialize, "", "initialize", params, InitializeAnswerBytes, nil)
	if err != nil {
		return "", err
	}
	answered, err := result(PurposeInitialize, got, id)
	if err != nil {
		return "", err
	}
	capabilities, server := answered.Get("capabilities"), answered.Get("serverInfo")
	version := answered.Get("protocolVersion")
	if !version.IsString() || version.Str() != ProtocolVersion || !capabilities.IsObject() || !capabilities.Get("tools").IsObject() || !server.IsObject() || !server.Get("name").IsString() || server.Get("name").Str() != b.pin.trust.Authority {
		return "", refusal(ProtocolMismatch, NotStarted)
	}
	if !got.hasSession || !sessionID.MatchString(got.session) {
		return "", refusal(ProtocolMismatch, NotStarted)
	}
	b.mu.Lock()
	closed := b.closed
	b.mu.Unlock()
	if closed {
		return got.session, nil
	}
	noted, _, err := b.post(ctx, PurposeInitialized, got.session, "", "", ErrorBytes, nil)
	if err != nil {
		return got.session, err
	}
	if noted.status != 202 {
		if _, err := result(PurposeInitialized, noted, 0); err != nil {
			return got.session, err
		}
	}
	return got.session, nil
}

// current is the session, or the one the shared initialize opens, waited for under ctx.
func (b *Bridge) current(ctx context.Context) (string, error) {
	b.mu.Lock()
	session := b.session
	b.mu.Unlock()
	if session != "" {
		return session, nil
	}
	if ctx.Err() != nil {
		return "", refusal(Timeout, NotStarted)
	}
	o, err := b.open()
	if err != nil {
		return "", err
	}
	select {
	case <-o.done:
		return o.session, o.err
	case <-ctx.Done():
		return "", refusal(Timeout, NotStarted)
	}
}

// renew is the session after expired met the front's unknown-session answer: a new one, opened once
// for every request that met it.
func (b *Bridge) renew(ctx context.Context, expired string) (string, error) {
	b.forget(expired)
	return b.current(ctx)
}

func (b *Bridge) forget(expired string) {
	b.mu.Lock()
	if b.session == expired {
		b.session = ""
	}
	b.mu.Unlock()
}

func (b *Bridge) isClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed
}

// expired is whether an answer is the front's answer to an unknown transport session, the one answer
// a request is sent again for.
func expired(a answer, sentSession string) bool {
	if sentSession == "" || a.status != 404 || !a.json {
		return false
	}
	code, text := frontCode(a)
	return text && code == expiredCode
}

// send is a listing or a call: sent in the current session and, only after the front's answer to an
// unknown session, sent once more in a new one, with the callback asked again.
func (b *Bridge) send(ctx context.Context, purpose Purpose, method, params string, limit int64, c *call) (*runcontext.Value, error) {
	session, err := b.current(ctx)
	if err != nil {
		if purpose == PurposeCall {
			return nil, before(err)
		}
		return nil, err
	}
	got, id, err := b.post(ctx, purpose, session, method, params, limit, c)
	if err != nil {
		return nil, err
	}
	if expired(got, session) {
		if session, err = b.renew(ctx, session); err != nil {
			if purpose == PurposeCall {
				return nil, before(err)
			}
			return nil, err
		}
		if got, id, err = b.post(ctx, purpose, session, method, params, limit, c); err != nil {
			return nil, err
		}
		if expired(got, session) {
			return nil, refusal(TransportSessionExpired, NotStarted)
		}
	}
	return result(purpose, got, id)
}

// CurrentDescriptorSnapshot lists the front's tools and returns the approved bytes, or refuses where
// the listing differs from the pin. It is bounded by ctx and by the observation timeout, and ended by
// Close.
func (b *Bridge) CurrentDescriptorSnapshot(ctx context.Context) ([]byte, error) {
	bounded, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	work, err := b.begin(cancel)
	if err != nil {
		return nil, err
	}
	defer b.end(work)
	listed, err := b.list(bounded)
	if err != nil {
		return nil, err
	}
	if err := b.compare(listed); err != nil {
		return nil, err
	}
	return append([]byte{}, b.pin.bytes...), nil
}

// list is an observation's listing, and once more after a passing failure (ADR-0034, note of
// 2026-12-28). The two share the observation's bound: the first has at most half of what is left of
// it, the second the rest. The answer that ends the observation is compared with the pin, whichever
// listing it answered.
func (b *Bridge) list(bounded context.Context) (*runcontext.Value, error) {
	share := b.timeout
	if deadline, ok := bounded.Deadline(); ok {
		share = time.Until(deadline)
	}
	first, stop := context.WithTimeout(bounded, max(share/2, time.Millisecond))
	defer stop()
	ctx := first
	for last := false; ; last = true {
		listed, resend, err := b.listOnce(ctx, last)
		if err == nil && !resend {
			return listed, nil
		}
		if err != nil {
			if last {
				return nil, err
			}
			wait, ok := b.passing(err, ctx, bounded)
			if !ok || !b.pause(bounded, wait) {
				return nil, err
			}
		}
		ctx = bounded
	}
}

// listOnce is one listing in the current session. The front's answer to an unknown session forgets
// that session and answers resend, for the observation's second listing to open a new one; on the
// second listing it is refused.
func (b *Bridge) listOnce(ctx context.Context, last bool) (*runcontext.Value, bool, error) {
	session, err := b.current(ctx)
	if err != nil {
		return nil, false, err
	}
	got, id, err := b.post(ctx, PurposeList, session, "tools/list", "{}", ListAnswerBytes, nil)
	if err != nil {
		return nil, false, err
	}
	if expired(got, session) {
		if last {
			return nil, false, refusal(TransportSessionExpired, NotStarted)
		}
		b.forget(session)
		return nil, true, nil
	}
	listed, err := result(PurposeList, got, id)
	return listed, false, err
}

// passing is whether a first listing's failure is a passing one, and the wait before the second: its
// own share of the bound ran out, the connection failed, or the front answered 401, 429 or 503 (with
// the wait it named). Never once the helper is closed, the caller's context ended or the
// observation's bound passed.
func (b *Bridge) passing(err error, try, bounded context.Context) (time.Duration, bool) {
	if bounded.Err() != nil || b.isClosed() {
		return 0, false
	}
	if try.Err() != nil {
		return 0, true
	}
	r, ok := err.(*Refusal)
	if !ok {
		return 0, false
	}
	if r.Code == ConnectionFailed {
		return 0, true
	}
	return r.wait, r.passing
}

// pause waits before the second listing, within the observation's bound: false where no time would be
// left, or once the bound ends (Close ends it at once).
func (b *Bridge) pause(bounded context.Context, wait time.Duration) bool {
	if deadline, ok := bounded.Deadline(); ok && wait >= time.Until(deadline) {
		return false
	}
	if wait > 0 {
		if b.paused != nil {
			b.paused(wait)
		}
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-bounded.Done():
			return false
		}
	}
	return bounded.Err() == nil && !b.isClosed()
}

// compare is the observation's checks (ADR-0034 §4, 2), each authorized tool against the pin.
func (b *Bridge) compare(listed *runcontext.Value) error {
	tools := listed.Get("tools")
	if !tools.IsArray() || listed.Has("nextCursor") {
		return refusal(ListMalformed, NotStarted)
	}
	byName := map[string]*runcontext.Value{}
	for _, entry := range tools.Items() {
		if !entry.IsObject() || !entry.Get("name").IsString() {
			return refusal(ListMalformed, NotStarted)
		}
		name := entry.Get("name").Str()
		if byName[name] != nil {
			return refusal(ListMalformed, NotStarted)
		}
		byName[name] = entry
	}
	same := func(v *runcontext.Value, want string) bool { return v.IsString() && v.Str() == want }
	for _, tool := range b.pin.names {
		approved := b.pin.tools[tool]
		entry := byName[b.pin.approval.Platform+"."+tool]
		if entry == nil {
			return refusal(ToolUnlisted, NotStarted)
		}
		meta := entry.Get("_meta")
		if meta == nil {
			return refusal(SnapshotUnnamed, NotStarted)
		}
		if !meta.IsObject() {
			return refusal(ListMalformed, NotStarted)
		}
		if !meta.Has(snapshotMeta) {
			return refusal(SnapshotUnnamed, NotStarted)
		}
		if !same(meta.Get(snapshotMeta), b.pin.digest) {
			return refusal(SnapshotChanged, NotStarted)
		}
		if !same(meta.Get(statementMeta), b.pin.run.Statement) {
			return refusal(StatementChanged, NotStarted)
		}
		experimental := meta.Get("experimental")
		if experimental != nil && experimental.Kind() != runcontext.KindBool {
			return refusal(ListMalformed, NotStarted)
		}
		checkKind := meta.Get("checkKind")
		sameCheck := checkKind == nil && approved.CheckKind == "" || approved.CheckKind != "" && same(checkKind, approved.CheckKind)
		listedExperimental := experimental != nil && experimental.Truth()
		approvedExperimental := approved.Experimental != nil && *approved.Experimental
		if !same(meta.Get("operation"), approved.Operation) || !same(meta.Get("effect"), approved.Effect) || !sameCheck || listedExperimental != approvedExperimental {
			return refusal(TaxonomyChanged, NotStarted)
		}
		pinnedDigest := b.pin.snapshot.Tools[tool].DescriptorDigest
		if digest := meta.Get("descriptorDigest"); digest != nil && pinnedDigest != "" && !same(digest, pinnedDigest) {
			return refusal(SnapshotChanged, NotStarted)
		}
	}
	return nil
}

// arguments is the call's arguments as JSON.stringify writes the value they hold, or a refusal where
// they are not JSON or hold a lone surrogate, which no JSON text the front reads can carry here.
func arguments(args json.RawMessage) (string, error) {
	if !strict(args, true) {
		return "", refusal(RequestTooLarge, NotStarted)
	}
	value, err := runcontext.ParseJSON(args)
	if err != nil {
		return "", refusal(RequestTooLarge, NotStarted)
	}
	return string(value.JSON()), nil
}

// callParams is a call's params, checked against the front's bound: the tool as the front names it,
// the arguments, and the receipt session and approved snapshot in _meta.
func (b *Bridge) callParams(tool string, args json.RawMessage, receiptSession string) (string, error) {
	given, err := arguments(args)
	if err != nil {
		return "", err
	}
	params := `{"name":` + runcontext.QuoteJSON(b.pin.approval.Platform+"."+tool) + `,"arguments":` + given +
		`,"_meta":{` + runcontext.QuoteJSON(sessionMeta) + `:` + runcontext.QuoteJSON(receiptSession) + `,` +
		runcontext.QuoteJSON(snapshotMeta) + `:` + runcontext.QuoteJSON(b.pin.digest) + `}}`
	if err := message("tools/call", params); err != nil {
		return "", err
	}
	return params, nil
}

func (b *Bridge) executor(tool string) func(context.Context, json.RawMessage) (runcontext.ToolResult, error) {
	return func(ctx context.Context, args json.RawMessage) (runcontext.ToolResult, error) {
		if b.pin.tools[tool] == nil {
			return runcontext.ToolResult{}, refusal(ToolNotPinned, NotStarted)
		}
		// A call runs only inside an admitted gateway invocation, which the package begins for a source
		// that carries gatewayReceipt and no other: a call lifted onto another declaration is refused.
		invocation, admitted := runcontext.GatewayInvocation(ctx)
		if !admitted {
			return runcontext.ToolResult{}, refusal(NotAdmitted, NotStarted)
		}
		work, err := b.begin(nil)
		if err != nil {
			return runcontext.ToolResult{}, err
		}
		defer b.end(work)
		if ctx.Err() != nil {
			return runcontext.ToolResult{}, refusal(Timeout, NotStarted)
		}
		params, err := b.callParams(tool, args, invocation.ReceiptSession)
		if err != nil {
			return runcontext.ToolResult{}, err
		}
		answered, err := b.send(ctx, PurposeCall, "tools/call", params, CallAnswerBytes, &call{tool: tool, callID: runcontext.CallIDOf(ctx), delegated: invocation.Delegated})
		if err != nil {
			return runcontext.ToolResult{}, err
		}
		if isError := answered.Get("isError"); isError != nil && isError.Kind() == runcontext.KindBool && isError.Truth() {
			return runcontext.ToolResult{}, toolError(answered.Get("structuredContent"))
		}
		// The front's result as it sent it: the package verifies it, and the helper adds nothing.
		return runcontext.ReadToolResult(answered), nil
	}
}

// frontBusy is whether a tool error is the front's own overload, in the form the front sends it. The
// front relays a signer's refusal with the signer's status and code, so a listed code alone does not
// say the front forwarded nothing.
func frontBusy(content *runcontext.Value, code string, text bool) bool {
	if !text {
		return false
	}
	if overloadCodes[code] {
		outcome := content.Get("outcome")
		return !content.Has("status") && outcome.IsString() && outcome.Str() == "overload"
	}
	if unsentCodes[code] {
		status := content.Get("status")
		return status != nil && status.Kind() == runcontext.KindNumber && status.Num() == 503
	}
	return false
}

// toolError is a tool error of the front, read by its code and the form the front sends it in
// (ADR-0034 §6).
func toolError(content *runcontext.Value) *Refusal {
	if !content.IsObject() {
		return refusal(GatewayRefused, Unknown)
	}
	codeValue := content.Get("code")
	code, text := "", codeValue.IsString()
	var front any
	if text {
		code, front = codeValue.Str(), codeValue.Str()
	}
	if text && code == notServed {
		return refusalWith(SnapshotNotServed, NotStarted, front)
	}
	if frontBusy(content, code, text) {
		return refusalWith(Busy, NotStarted, front)
	}
	if outcome := content.Get("outcome"); outcome.IsString() && outcome.Str() == "unknown" {
		return refusalWith(OutcomeUnknown, Unknown, front)
	}
	outcome := Unknown
	if status := content.Get("status"); integer(status) && status.Num() >= 400 && status.Num() <= 499 && status.Num() != 408 {
		outcome = Refused
	}
	return refusalWith(GatewayRefused, outcome, front)
}

// Close ends the transport session. Every later call and observation is refused not-admitted. It
// ends the observations in flight, waits for the initialize in flight (within the observation
// timeout, so the session the front opens is ended too) and the calls in flight (each under its own
// context), sends the DELETE with credentials asked for it, and closes the helper's idle
// connections, so no goroutine of the helper outlives it. Its failures are not kept or shown: the
// session ends at the front's idle bound otherwise.
func (b *Bridge) Close() error {
	b.closeOnce.Do(b.close)
	return nil
}

func (b *Bridge) close() {
	b.mu.Lock()
	b.closed = true
	for _, cancel := range b.cancels {
		cancel()
	}
	b.mu.Unlock()
	b.work.Wait()
	b.mu.Lock()
	session := b.session
	b.session = ""
	b.mu.Unlock()
	defer b.transport.CloseIdleConnections()
	if session == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), b.timeout)
	defer cancel()
	headers, err := credentialHeaders(ctx, b.credentials, CredentialRequest{Purpose: PurposeEnd, URL: b.endpoint.text, Method: http.MethodDelete}, nil)
	if err != nil {
		return
	}
	headers = append(headers, header{"Accept", "application/json"}, header{"Mcp-Protocol-Version", ProtocolVersion}, header{"Mcp-Session-Id", session})
	_, _ = b.exchange(ctx, http.MethodDelete, headers, nil, ErrorBytes)
}

func copyTaxonomy(t *runcontext.ToolTaxonomy) *runcontext.ToolTaxonomy {
	if t == nil {
		return nil
	}
	out := *t
	if t.Experimental != nil {
		experimental := *t.Experimental
		out.Experimental = &experimental
	}
	return &out
}

func copyApproval(a *runcontext.DescriptorApproval) runcontext.DescriptorApproval {
	out := *a
	if a.Endpoint != nil {
		text := *a.Endpoint
		out.Endpoint = &text
	}
	if a.ToolTaxonomies != nil {
		out.ToolTaxonomies = make(map[string]*runcontext.ToolTaxonomy, len(a.ToolTaxonomies))
		for name, t := range a.ToolTaxonomies {
			out.ToolTaxonomies[name] = copyTaxonomy(t)
		}
	}
	return out
}

func copyTrust(t *runcontext.GatewayReceiptTrust) runcontext.GatewayReceiptTrust {
	out := *t
	if t.Adapter != nil {
		adapter := *t.Adapter
		out.Adapter = &adapter
	}
	if t.Descriptors != nil {
		out.Descriptors = make(map[string]runcontext.GatewayDescriptorPin, len(t.Descriptors))
		for name, pin := range t.Descriptors {
			if pin.Approved != nil {
				pin.Approved = append(make([]runcontext.GatewayDescriptorPair, 0, len(pin.Approved)), pin.Approved...)
			}
			out.Descriptors[name] = pin
		}
	}
	return out
}

func copySource(s Source) Source {
	if s.Identity != nil {
		identity := *s.Identity
		s.Identity = &identity
	}
	if s.GatewayScope != nil {
		scope := *s.GatewayScope
		s.GatewayScope = &scope
	}
	return s
}
