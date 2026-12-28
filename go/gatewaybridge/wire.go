package gatewaybridge

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	runcontext "github.com/Judgment-Pack/judgment-pack-agent/go/context"
)

// ProtocolVersion is the MCP version the helper speaks and the front answers.
const ProtocolVersion = "2025-06-18"

// The front's bound on one message (mcpMaxMessageBytes), and the bound an error answer is read to,
// only for its code.
const (
	MessageBytes = 1 << 20
	ErrorBytes   = 64 << 10
)

// answer is one answer as the helper sees it: its status, its media type, the session it names, and
// its body read within a bound.
type answer struct {
	status     int
	json       bool
	session    string
	hasSession bool
	retryAfter string
	body       []byte
	tooLarge   bool
}

// noAnswer is why a request has no answer: its context ended before it was sent, the redirect it
// was, its context ended while it was in flight, or the connection failed.
type noAnswer int

const (
	notSent noAnswer = iota + 1
	redirected
	aborted
	connectionFailed
)

func mediaTypeJSON(value string, present bool) bool {
	if !present {
		return false
	}
	kind, _, _ := strings.Cut(value, ";")
	return strings.ToLower(strings.TrimSpace(kind)) == "application/json"
}

// joined is a header's values as one text, as a browser's fetch reads a header sent more than once.
func joined(h http.Header, name string) (string, bool) {
	values := h.Values(name)
	if len(values) == 0 {
		return "", false
	}
	return strings.Join(values, ", "), true
}

// exchange sends one request to the endpoint, never following a redirect, and reads its answer within
// limit bytes (ErrorBytes for a status other than 200). A redirect is refused with nothing of it read
// (transport.go).
func (b *Bridge) exchange(ctx context.Context, method string, headers []header, body []byte, limit int64) (answer, noAnswer) {
	if ctx.Err() != nil {
		return answer{}, notSent
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, b.endpoint.target.String(), reader)
	if err != nil {
		return answer{}, connectionFailed
	}
	for _, h := range headers {
		request.Header.Set(h.name, h.value)
	}
	response, err := b.client.Do(request)
	if err != nil {
		if errors.Is(err, errRedirected) {
			return answer{}, redirected
		}
		if ctx.Err() != nil {
			return answer{}, aborted
		}
		return answer{}, connectionFailed
	}
	defer response.Body.Close()
	bound := int64(ErrorBytes)
	if response.StatusCode == 200 {
		bound = limit
	}
	out := answer{status: response.StatusCode}
	contentType, present := joined(response.Header, "Content-Type")
	out.json = mediaTypeJSON(contentType, present)
	out.session, out.hasSession = joined(response.Header, "Mcp-Session-Id")
	out.retryAfter, _ = joined(response.Header, "Retry-After")
	if response.ContentLength > bound {
		out.tooLarge = true
		return out, 0
	}
	read, err := io.ReadAll(io.LimitReader(response.Body, bound+1))
	if err != nil {
		if ctx.Err() != nil {
			return answer{}, aborted
		}
		return answer{}, connectionFailed
	}
	if int64(len(read)) > bound {
		out.tooLarge = true
		return out, 0
	}
	out.body = read
	return out, 0
}

// strictJSON is the body read as the package's strict JSON reader reads it (strict UTF-8, no lone
// surrogate, no member named twice, nothing after the value), then as plain values; nil where it is
// not JSON.
func strictJSON(body []byte) *runcontext.Value {
	if !strict(body, false) {
		return nil
	}
	value, err := runcontext.ParseJSON(body)
	if err != nil {
		return nil
	}
	return value
}

// frontCode is the front's own code member of a JSON error body, where it is text.
func frontCode(a answer) (string, bool) {
	if !a.json || a.tooLarge {
		return "", false
	}
	value := strictJSON(a.body)
	if !value.IsObject() {
		return "", false
	}
	code := value.Get("code")
	if !code.IsString() {
		return "", false
	}
	return code.Str(), true
}

// strict is the TypeScript helper's strict reader (readDescriptorJSON) over bytes: valid UTF-8, no
// lone surrogate escape, no member named twice, a container nested at most 128 deep, finite numbers,
// and nothing but whitespace after the value. With duplicates, a member named twice is read as
// JSON.parse reads it, last one kept.
func strict(data []byte, duplicates bool) bool {
	if !utf8.Valid(data) {
		return false
	}
	r := &reader{data: data, duplicates: duplicates}
	if !r.value(0) {
		return false
	}
	r.space()
	return r.at == len(data)
}

type reader struct {
	data       []byte
	at         int
	duplicates bool
}

func (r *reader) space() {
	for r.at < len(r.data) {
		switch r.data[r.at] {
		case ' ', '\t', '\n', '\r':
			r.at++
		default:
			return
		}
	}
}

func (r *reader) peek() byte {
	if r.at < len(r.data) {
		return r.data[r.at]
	}
	return 0
}

func (r *reader) value(depth int) bool {
	r.space()
	switch c := r.peek(); c {
	case '"':
		_, ok := r.string()
		return ok
	case '{', '[':
		if depth > 128 {
			return false
		}
		r.at++
		r.space()
		if c == '[' {
			if r.peek() == ']' {
				r.at++
				return true
			}
			for {
				if !r.value(depth + 1) {
					return false
				}
				r.space()
				end := r.peek()
				r.at++
				if end == ']' {
					return true
				}
				if end != ',' {
					return false
				}
			}
		}
		if r.peek() == '}' {
			r.at++
			return true
		}
		seen := map[string]bool{}
		for {
			r.space()
			if r.peek() != '"' {
				return false
			}
			key, ok := r.string()
			if !ok || seen[key] && !r.duplicates {
				return false
			}
			seen[key] = true
			r.space()
			if r.peek() != ':' {
				return false
			}
			r.at++
			if !r.value(depth + 1) {
				return false
			}
			r.space()
			end := r.peek()
			r.at++
			if end == '}' {
				return true
			}
			if end != ',' {
				return false
			}
		}
	}
	for _, literal := range []string{"true", "false", "null"} {
		if bytes.HasPrefix(r.data[r.at:], []byte(literal)) {
			r.at += len(literal)
			return true
		}
	}
	return r.number()
}

// number reads -?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)? and holds it finite.
func (r *reader) number() bool {
	start := r.at
	digits := func() int {
		n := 0
		for r.at < len(r.data) && r.data[r.at] >= '0' && r.data[r.at] <= '9' {
			r.at++
			n++
		}
		return n
	}
	if r.peek() == '-' {
		r.at++
	}
	switch {
	case r.peek() == '0':
		r.at++
	case r.peek() >= '1' && r.peek() <= '9':
		digits()
	default:
		return false
	}
	if r.peek() == '.' && r.at+1 < len(r.data) && r.data[r.at+1] >= '0' && r.data[r.at+1] <= '9' {
		r.at++
		digits()
	}
	if c := r.peek(); c == 'e' || c == 'E' {
		mark := r.at
		r.at++
		if c := r.peek(); c == '+' || c == '-' {
			r.at++
		}
		if digits() == 0 {
			r.at = mark
		}
	}
	number, err := strconv.ParseFloat(string(r.data[start:r.at]), 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return false
	}
	return !math.IsInf(number, 0)
}

// string reads one string: its escapes as JSON writes them, no control character, and no lone
// surrogate.
func (r *reader) string() (string, bool) {
	r.at++
	var out []rune
	for r.at < len(r.data) {
		c := r.data[r.at]
		switch {
		case c == '"':
			r.at++
			return string(out), true
		case c < 0x20:
			return "", false
		case c == '\\':
			if r.at+1 >= len(r.data) {
				return "", false
			}
			escape := r.data[r.at+1]
			r.at += 2
			switch escape {
			case '"', '\\', '/':
				out = append(out, rune(escape))
			case 'b':
				out = append(out, '\b')
			case 'f':
				out = append(out, '\f')
			case 'n':
				out = append(out, '\n')
			case 'r':
				out = append(out, '\r')
			case 't':
				out = append(out, '\t')
			case 'u':
				unit, ok := r.hex()
				if !ok {
					return "", false
				}
				switch {
				case utf16.IsSurrogate(rune(unit)) && unit < 0xdc00:
					if r.at+1 >= len(r.data) || r.data[r.at] != '\\' || r.data[r.at+1] != 'u' {
						return "", false
					}
					r.at += 2
					low, ok := r.hex()
					if !ok || low < 0xdc00 || low > 0xdfff {
						return "", false
					}
					out = append(out, utf16.DecodeRune(rune(unit), rune(low)))
				case utf16.IsSurrogate(rune(unit)):
					return "", false
				default:
					out = append(out, rune(unit))
				}
			default:
				return "", false
			}
		default:
			read, size := utf8.DecodeRune(r.data[r.at:])
			out = append(out, read)
			r.at += size
		}
	}
	return "", false
}

func (r *reader) hex() (uint16, bool) {
	if r.at+4 > len(r.data) {
		return 0, false
	}
	unit, err := strconv.ParseUint(string(r.data[r.at:r.at+4]), 16, 16)
	if err != nil {
		return 0, false
	}
	r.at += 4
	return uint16(unit), true
}
