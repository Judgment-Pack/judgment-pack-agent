package gatewaybridge_test

// The host guide's Go example (docs/design/gateway-bridge-host.md). go vet and go test compile it; it
// has no Output comment, so it is not run. tests/test_gateway_bridge_guide.py holds each region the
// guide shows to the guide's text.

// guide:imports
import (
	"context"
	"errors"
	"log"
	"net/http"

	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
	"github.com/Judgment-Pack/judgment-pack-agent/go/gatewaybridge"
)

// end

// guide:credentials
// RunCredentials is what the host holds for one run and one principal.
type RunCredentials struct {
	// Token answers the principal's bearer token for the gateway, current for this request.
	Token func(ctx context.Context) (string, error)
	// Delegation is set only for a delegated run: the delegation made for this request's URL and method.
	Delegation func(ctx context.Context, url, method string) (gatewaybridge.Delegation, error)
}

// Credentials is the callback the helper asks before every request it sends.
func (run RunCredentials) Credentials(ctx context.Context, request gatewaybridge.CredentialRequest) (gatewaybridge.Credentials, error) {
	bearer, err := run.Token(ctx)
	if err != nil {
		return gatewaybridge.Credentials{}, err
	}
	// A delegation goes with every call of a delegated run, and with nothing else.
	if request.Purpose != gatewaybridge.PurposeCall || run.Delegation == nil {
		return gatewaybridge.Credentials{Bearer: bearer}, nil
	}
	delegation, err := run.Delegation(ctx, request.URL, request.Method)
	if err != nil {
		return gatewaybridge.Credentials{}, err
	}
	return gatewaybridge.Credentials{Bearer: bearer, Delegation: &delegation}, nil
}

// end

// guide:make
// OpenGatewayTools makes one helper for one run and one principal, from the declaration the person
// approved. A nil transport leaves the helper its own.
func OpenGatewayTools(run RunCredentials, pin gatewaybridge.Pin, transport *http.Transport) (*gatewaybridge.Bridge, error) {
	options := gatewaybridge.Options{
		Endpoint:    "https://gateway.example/mcp",
		Credentials: run.Credentials,
		Source:      gatewaybridge.Source{ID: "tickets", Trust: "connected"},
		Pin:         pin,
	}
	// Set Transport only to a transport that is there: a nil *http.Transport in it is refused.
	if transport != nil {
		options.Transport = transport
	}
	bridge, err := gatewaybridge.New(options)
	var refusal *gatewaybridge.Refusal
	if errors.As(err, &refusal) {
		// A refusal here is the configuration's: the pin, the endpoint or the transport. Nothing was sent.
		log.Printf("gateway tools not offered: %s", refusal.Code)
	}
	return bridge, err
}

// WithGatewayTools runs body with the helper's tools beside the host's own, and ends the front
// session after it.
func WithGatewayTools(session runcontext.Session, run RunCredentials, pin gatewaybridge.Pin, body func(runcontext.Session) error) error {
	bridge, err := OpenGatewayTools(run, pin, nil)
	if err != nil {
		return err
	}
	defer func() { _ = bridge.Close() }()
	// Declare the tools as the helper built them: each is declared on bridge.Source().
	session.HostTools = append(append([]runcontext.HostTool(nil), session.HostTools...), bridge.Tools()...)
	return body(session)
}

// end

func Example() {
	run := RunCredentials{Token: func(context.Context) (string, error) { return "synthetic-example-token", nil }}
	var pin gatewaybridge.Pin      // the declaration the person approved
	var session runcontext.Session // the host's session, with its own tools
	_ = WithGatewayTools(session, run, pin, func(session runcontext.Session) error {
		// Run the adapter with session here.
		return nil
	})
}
