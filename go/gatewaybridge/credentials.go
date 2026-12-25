package gatewaybridge

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"regexp"
	"unicode/utf8"
)

// Purpose is what one HTTP request is for.
type Purpose string

// The five purposes: initialize, its notifications/initialized, a tools/list, a tools/call, and the
// DELETE that ends the session.
const (
	PurposeInitialize  Purpose = "initialize"
	PurposeInitialized Purpose = "initialized"
	PurposeList        Purpose = "list"
	PurposeCall        Purpose = "call"
	PurposeEnd         Purpose = "end"
)

// CredentialRequest is one HTTP request, as the helper hands it to the host's callback.
type CredentialRequest struct {
	Purpose Purpose
	// URL is the endpoint text exactly as configured, byte for byte: the URL a DPoP proof is made for.
	URL string
	// Method is POST, or DELETE for the end of the session.
	Method string
	// Tool is, for a call, the approved tool's name as the snapshot names it.
	Tool string
	// CallID is, for a call, the package's call id, where it gave one.
	CallID string
}

// Delegation is a delegated call's credentials, each sent as the header the front reads, byte for
// byte. A nil Proof or Chain sends no such header; an empty one is malformed.
type Delegation struct {
	// Authorization is the Delegation-Authorization value: its scheme and credential, at most 256 bytes.
	Authorization string
	// Proof is the DPoP proof the host made for the request's URL and method, at most 8,192 bytes.
	Proof *string
	// Chain is the delegation chain's JSON text; the helper sends it as unpadded base64url, at most
	// 32 KiB encoded.
	Chain *string
}

// Credentials is what the callback answers: a bearer, and for a call in a delegated run, the
// delegation. It prints, encodes and logs as redacted.
type Credentials struct {
	Bearer     string
	Delegation *Delegation
}

// CredentialsFunc is the host's callback, asked once for every HTTP request the helper sends, under
// that request's context. It runs on the goroutine that sends the request, so it must return when
// the context ends. The helper keeps nothing it answers past that request.
type CredentialsFunc func(ctx context.Context, request CredentialRequest) (Credentials, error)

// The credential bounds (ADR-0034 §3).
const (
	BearerBytes                  = 8 << 10
	DelegationAuthorizationBytes = 256
	ProofBytes                   = 8192
	ChainEncodedBytes            = 32 << 10
)

const redacted = "[redacted]"

// Format prints the credentials as redacted under every verb.
func (Credentials) Format(state fmt.State, _ rune) {
	_, _ = state.Write([]byte("gatewaybridge.Credentials" + redacted))
}

// String is the credentials redacted.
func (Credentials) String() string { return "gatewaybridge.Credentials" + redacted }

// GoString is the credentials redacted.
func (Credentials) GoString() string { return "gatewaybridge.Credentials" + redacted }

// MarshalJSON encodes the credentials as the redacted marker.
func (Credentials) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }

// LogValue logs the credentials as the redacted marker.
func (Credentials) LogValue() slog.Value { return slog.StringValue(redacted) }

// Format prints the delegation as redacted under every verb.
func (Delegation) Format(state fmt.State, _ rune) {
	_, _ = state.Write([]byte("gatewaybridge.Delegation" + redacted))
}

// String is the delegation redacted.
func (Delegation) String() string { return "gatewaybridge.Delegation" + redacted }

// GoString is the delegation redacted.
func (Delegation) GoString() string { return "gatewaybridge.Delegation" + redacted }

// MarshalJSON encodes the delegation as the redacted marker.
func (Delegation) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }

// LogValue logs the delegation as the redacted marker.
func (Delegation) LogValue() slog.Value { return slog.StringValue(redacted) }

// A header value the platform would not change: visible ASCII, spaces inside only.
var spaced = regexp.MustCompile(`^[!-~](?:[ !-~]*[!-~])?$`)

// header is one request header, its name as the front reads it.
type header struct{ name, value string }

// ask calls the callback once, on this goroutine, under the request's context. Its error, its panic
// and its values are never kept, shown or copied.
func ask(ctx context.Context, callback CredentialsFunc, request CredentialRequest) (answer Credentials, ok bool) {
	if ctx.Err() != nil {
		return Credentials{}, false
	}
	defer func() {
		if recover() != nil {
			answer, ok = Credentials{}, false
		}
	}()
	answer, err := callback(ctx, request)
	if err != nil || ctx.Err() != nil {
		return Credentials{}, false
	}
	return answer, true
}

// credentialHeaders asks the callback for one request and checks what it answers before anything is
// sent. delegated is nil for a listing, an initialize and the end of a session, which carry the
// bearer only, as the front reads them; for a call it says whether the run is delegated. Every
// failure is a fixed refusal.
func credentialHeaders(ctx context.Context, callback CredentialsFunc, request CredentialRequest, delegated *bool) ([]header, error) {
	answer, ok := ask(ctx, callback, request)
	if !ok {
		return nil, refusal(CredentialsUnavailable, NotStarted)
	}
	bearer := answer.Bearer
	if bearer == "" {
		return nil, refusal(CredentialsMissing, NotStarted)
	}
	if len(bearer) > BearerBytes || !visible.MatchString(bearer) {
		return nil, refusal(CredentialsMalformed, NotStarted)
	}
	headers := []header{{"Authorization", "Bearer " + bearer}}
	if delegated == nil {
		return headers, nil
	}
	delegation := answer.Delegation
	if delegation == nil {
		if *delegated {
			return nil, refusal(DelegationMissing, NotStarted)
		}
		return headers, nil
	}
	if !*delegated {
		return nil, refusal(DelegationUnexpected, NotStarted)
	}
	if delegation.Authorization == "" {
		return nil, refusal(CredentialsMissing, NotStarted)
	}
	if len(delegation.Authorization) > DelegationAuthorizationBytes || !spaced.MatchString(delegation.Authorization) {
		return nil, refusal(CredentialsMalformed, NotStarted)
	}
	headers = append(headers, header{"Delegation-Authorization", delegation.Authorization})
	if proof := delegation.Proof; proof != nil {
		if *proof == "" || len(*proof) > ProofBytes || !visible.MatchString(*proof) {
			return nil, refusal(CredentialsMalformed, NotStarted)
		}
		headers = append(headers, header{"Dpop", *proof})
	}
	if chain := delegation.Chain; chain != nil {
		if *chain == "" || !utf8.ValidString(*chain) || (len(*chain)*4+2)/3 > ChainEncodedBytes {
			return nil, refusal(CredentialsMalformed, NotStarted)
		}
		headers = append(headers, header{"Delegation-Chain", base64.RawURLEncoding.EncodeToString([]byte(*chain))})
	}
	return headers, nil
}
