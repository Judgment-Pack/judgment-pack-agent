package gatewaybridge

import (
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// endpoint is the endpoint as configured, which the callback is handed byte for byte, and the URL
// the helper sends every request to: the text with its dot segments resolved, as a browser's URL
// parser resolves them.
type endpoint struct {
	text   string
	target *url.URL
}

var (
	visible = regexp.MustCompile(`^[!-~]+$`)
	octet   = regexp.MustCompile(`^(?:0|[1-9][0-9]{0,2})$`)
	port    = regexp.MustCompile(`^:[0-9]{1,5}$`)
)

// loopbackLiteral is 127.0.0.0/8 written as four decimal octets, or [::1]: a literal loopback
// address, never a name.
func loopbackLiteral(host string) bool {
	if host == "[::1]" {
		return true
	}
	parts := strings.Split(host, ".")
	if len(parts) != 4 || parts[0] != "127" {
		return false
	}
	for _, part := range parts {
		if !octet.MatchString(part) {
			return false
		}
		if n, _ := strconv.Atoi(part); n > 255 {
			return false
		}
	}
	return true
}

// readEndpoint is the endpoint rule (ADR-0034 §3): https, or http to a literal loopback address
// only; no user information, query or fragment; visible ASCII only. http://localhost is refused: a
// name is resolved by the platform, and the helper cannot hold that lookup to loopback.
func readEndpoint(text string) (endpoint, error) {
	refused := refusal(EndpointRefused, NotStarted)
	if len(text) > 2048 || !visible.MatchString(text) || strings.ContainsAny(text, `\@?#`) {
		return endpoint{}, refused
	}
	scheme := ""
	switch {
	case strings.HasPrefix(text, "https://"):
		scheme = "https"
	case strings.HasPrefix(text, "http://"):
		scheme = "http"
	default:
		return endpoint{}, refused
	}
	rest := text[len(scheme)+3:]
	authority, _, _ := strings.Cut(rest, "/")
	host := ""
	if strings.HasPrefix(authority, "[") {
		if end := strings.IndexByte(authority, ']'); end >= 0 {
			host = authority[:end+1]
		}
	} else {
		host, _, _ = strings.Cut(authority, ":")
	}
	portText := authority[len(host):]
	if host == "" || portText != "" && !port.MatchString(portText) {
		return endpoint{}, refused
	}
	if portText != "" {
		if n, _ := strconv.Atoi(portText[1:]); n > 65535 {
			return endpoint{}, refused
		}
	}
	if strings.HasPrefix(host, "[") {
		// An address in brackets is an IPv6 address with no zone, as a browser's URL parser holds it.
		addr, err := netip.ParseAddr(host[1 : len(host)-1])
		if err != nil || !addr.Is6() || addr.Zone() != "" {
			return endpoint{}, refused
		}
	}
	parsed, err := url.Parse(text)
	if err != nil || parsed.Scheme != scheme || parsed.User != nil || parsed.Opaque != "" || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || parsed.Host != authority {
		return endpoint{}, refused
	}
	if scheme == "http" && !loopbackLiteral(host) {
		return endpoint{}, refused
	}
	// The request goes to the path with its dot segments resolved; the callback is handed the text.
	target := parsed.ResolveReference(&url.URL{})
	return endpoint{text: text, target: target}, nil
}
