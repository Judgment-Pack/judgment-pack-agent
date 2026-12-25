package gatewaybridge

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"time"
)

// errRedirected is what the helper's client answers every redirect with: it never follows one.
var errRedirected = errors.New("gatewaybridge: redirect refused")

// refuseRedirect is the client's CheckRedirect.
func refuseRedirect(*http.Request, []*http.Request) error { return errRedirected }

// ownTransport is the helper's transport where the host gives none: Go's default settings, with no
// proxy from the environment (ADR-0034 §3).
func ownTransport() *http.Transport {
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
}

// proxyFromEnvironment is whether a transport's Proxy is http.ProxyFromEnvironment, the one the
// default transport carries.
func proxyFromEnvironment(proxy func(*http.Request) (*url.URL, error)) bool {
	return proxy != nil && reflect.ValueOf(proxy).Pointer() == reflect.ValueOf(http.ProxyFromEnvironment).Pointer()
}

// readTransport is the transport rule (ADR-0034 §3). The host gives an *http.Transport or nothing;
// anything else is refused. The helper sends through its own copy, so a later change to the host's
// value changes nothing it checked. The copy is refused where it skips certificate checks, where it
// dials TLS itself (the helper cannot see what that dial verifies), or where it takes its proxy from
// the environment, as the default transport does. A proxy the host names itself is the host's choice
// for an https endpoint; readProxy refuses any proxy for an http one.
func readTransport(given http.RoundTripper) (*http.Transport, error) {
	if given == nil {
		return ownTransport(), nil
	}
	host, ok := given.(*http.Transport)
	if !ok || host == nil {
		return nil, refusal(TransportRefused, NotStarted)
	}
	own := host.Clone()
	if own.TLSClientConfig != nil && own.TLSClientConfig.InsecureSkipVerify || own.DialTLS != nil || own.DialTLSContext != nil || proxyFromEnvironment(own.Proxy) {
		return nil, refusal(TransportRefused, NotStarted)
	}
	return own, nil
}

// readProxy is the proxy rule for a plain-http endpoint (ADR-0034 §3): a proxy would receive the
// bearer and the delegation headers in clear, so a transport with any proxy, even one the host names,
// is refused for an http endpoint. An https endpoint keeps readTransport's rule.
func readProxy(transport *http.Transport, target endpoint) error {
	if target.target.Scheme == "http" && transport.Proxy != nil {
		return refusal(TransportRefused, NotStarted)
	}
	return nil
}

// noRedirect answers every 3xx response with errRedirected, its body closed unread, before the
// client sees it: a 300, a 304, a 3xx with no Location and one whose Location does not parse are
// refused as a followed redirect is.
type noRedirect struct{ transport *http.Transport }

func (n noRedirect) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := n.transport.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		_ = response.Body.Close()
		return nil, errRedirected
	}
	return response, nil
}

// client is the helper's own client over its transport: it follows no redirect, by its round trip
// and by CheckRedirect, and keeps no cookie.
func client(transport *http.Transport) *http.Client {
	return &http.Client{Transport: noRedirect{transport: transport}, CheckRedirect: refuseRedirect}
}
