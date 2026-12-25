// Package gatewaybridge is an optional helper for hosts of the harness. It is a client of one
// gateway's MCP front over streamable HTTP, and it hands the harness one tool source whose tools call
// that front. The design is ADR-0034 (docs/adr/0034-gateway-mcp-bridge.md); the TypeScript package
// @judgment-pack/gateway-bridge is its twin, and both read the vectors under
// contract/testdata/gateway-bridge.
//
// The harness stays the judge. The helper returns the front's result untouched; the harness's source
// gate verifies the gateway receipt, binds it to the call and records its signature. The helper never
// signs, verifies or rewrites a receipt.
//
//	bridge, err := gatewaybridge.New(gatewaybridge.Options{
//		Endpoint:    "https://gateway.example/mcp",
//		Credentials: host.credentials, // asked before every request
//		Source:      gatewaybridge.Source{ID: "tickets", Trust: "connected"},
//		Pin:         gatewaybridge.Pin{Snapshot: snapshot, Digest: digest, Approval: &approval, Trust: &trust, Tools: []string{"query"}},
//	})
//	if err != nil { ... }
//	defer bridge.Close()
//	// Declare bridge.Tools() to the harness as any other host tools; each carries bridge's source.
//
// Make one helper for each run and principal. It holds one front session and one pin.
//
// # Declarations
//
// Declare the tools as the helper builds them. Each is declared on a source that carries the gateway
// receipt trust, so the harness verifies every result before anything of it is kept. A tool's
// Execute runs only inside the harness's admitted gateway invocation for that source: called on its
// own, or declared on a source without a gateway receipt, it refuses with nothing sent
// (not-admitted). The package begins a gateway invocation only for a source that carries a gateway
// receipt, under a context key no other package can set, so an Execute lifted onto a source without
// one is refused. Lifted onto another source that carries a gateway receipt, the call runs, and the
// package holds its result to that source's receipt verification.
//
// # Credentials
//
// The host's CredentialsFunc is asked before every request: the session's initialize, the
// initialized notice, each listing, each call, the one resend and the closing DELETE. It runs on the
// caller's goroutine under the request's context, and should return when that context ends. The
// helper keeps no credential between requests and writes none to a message, an error or a log line;
// Credentials and Delegation print, encode and log as redacted.
//
// The callback must not call Close: Close waits for the request the callback is serving, so it would
// wait on itself. A callback that ignores its context holds that request, and Close with it, until
// it returns.
//
// # The pin
//
// The pin is the approved descriptor snapshot: its canonical bytes, their digest, the approval
// record, the gateway receipt trust (with a Descriptors pin for the snapshot's binding) and the tools
// the run may call. New refuses a trust with no descriptor pin, a pin that does not hold together,
// and a tool the snapshot does not hold as read-external, before anything is sent. Before each call
// the harness asks CurrentDescriptorSnapshot; the helper lists the front's tools and refuses a
// listing that names another snapshot, another statement or another taxonomy. It never re-pins.
//
// # The endpoint and the transport
//
// https to any host, or http only to a literal loopback address (127.x.y.z or [::1]). No user name,
// password, query or fragment. A redirect is refused, never followed.
//
// Options.Transport is nil, for the helper's own transport, or an *http.Transport, which the helper
// copies at New. Any other http.RoundTripper is refused (transport-refused), and so is a transport
// that skips certificate checks, dials TLS itself or takes its proxy from the environment
// (http.ProxyFromEnvironment, as http.DefaultTransport does). For an https endpoint, a proxy the host
// names in its own transport is the host's choice. For an http endpoint any proxy is refused
// (transport-refused): it would receive the bearer and the delegation headers in clear. The helper's
// own transport takes no proxy.
//
// # Where it differs from the TypeScript package
//
//   - A percent-encoded host in the endpoint is refused (endpoint-refused); the TypeScript package
//     takes it as the platform's URL parser decodes it.
//   - Arguments that are not valid UTF-8 are refused before anything is sent, under the code the
//     build uses for arguments no JSON text carries (request-too-large).
//   - A transport that takes its proxy from the environment is refused (transport-refused), as the
//     TypeScript package refuses a process set to send its requests through one.
//   - The credentials callback runs under Close's wait: it must not call Close, and one that
//     ignores its context holds that request and Close.
//
// # Refusals
//
// Every refusal is a *Refusal, which unwraps to the harness's tool-failed failure, with a Code from
// Codes and an Outcome: not-started (the call did not reach the gateway's tool), refused (the front
// refused it) or unknown (it may have run). The helper sends a request once more only when the front
// answers that the session it named is unknown, and only once.
package gatewaybridge
