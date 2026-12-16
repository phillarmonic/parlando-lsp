// Package document provides URIs, immutable text snapshots, line indexes and
// exact position conversions for LSP documents.
package document

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// ErrInvalidURI reports a string that is not a valid DocumentUri.
var ErrInvalidURI = errors.New("document: invalid URI")

// URIError reports why a URI could not be parsed or normalized.
type URIError struct {
	Text   string
	Reason string
}

// Error returns a message naming the rejected URI and the reason.
func (e *URIError) Error() string {
	return fmt.Sprintf("document: invalid URI %q: %s", e.Text, e.Reason)
}

// Unwrap returns ErrInvalidURI so errors.Is matches the sentinel.
func (e *URIError) Unwrap() error { return ErrInvalidURI }

// URI is a validated, normalized LSP DocumentUri value. Its zero value is
// invalid; construct one with ParseURI. Two URIs that normalize to the same
// document compare equal.
type URI struct {
	raw string
}

// ParseURI parses and normalizes a DocumentUri. The scheme and query preserve
// their meaning, the scheme is lowercased, and percent-encoded path bytes are
// decoded and re-encoded canonically, so file:///a/%62 and file:///a/b name
// the same document. Unicode paths round-trip through UTF-8 percent encoding.
func ParseURI(text string) (URI, error) {
	if text == "" {
		return URI{}, &URIError{Text: text, Reason: "empty URI"}
	}
	u, err := url.Parse(text)
	if err != nil {
		return URI{}, &URIError{Text: text, Reason: err.Error()}
	}
	if u.Scheme == "" {
		return URI{}, &URIError{Text: text, Reason: "missing scheme"}
	}
	if !validScheme(u.Scheme) {
		return URI{}, &URIError{Text: text, Reason: "invalid scheme"}
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	// Canonicalize percent encoding without decoding reserved bytes such as
	// %2F into path separators. Non-ASCII bytes keep their UTF-8 escapes.
	if u.Opaque == "" {
		u.RawPath = normalizePercentEscapes(u.EscapedPath())
		u.RawFragment = normalizePercentEscapes(u.EscapedFragment())
	} else {
		u.Opaque = normalizePercentEscapes(u.Opaque)
	}
	return URI{raw: u.String()}, nil
}

func normalizePercentEscapes(s string) string {
	if !strings.ContainsRune(s, '%') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if s[i] == '%' && i+2 < len(s) {
			hi, okHi := hexValue(s[i+1])
			lo, okLo := hexValue(s[i+2])
			if okHi && okLo {
				decoded := hi<<4 | lo
				if isUnreserved(decoded) {
					b.WriteByte(decoded)
				} else {
					b.WriteByte('%')
					b.WriteByte(upperHex(hi))
					b.WriteByte(upperHex(lo))
				}
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func hexValue(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}

func upperHex(v byte) byte {
	if v < 10 {
		return '0' + v
	}
	return 'A' + (v - 10)
}

func isUnreserved(c byte) bool {
	return c >= 'A' && c <= 'Z' ||
		c >= 'a' && c <= 'z' ||
		c >= '0' && c <= '9' ||
		c == '-' || c == '.' || c == '_' || c == '~'
}

func validScheme(scheme string) bool {
	if scheme == "" {
		return false
	}
	for i := range len(scheme) {
		c := scheme[i]
		alpha := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		digit := c >= '0' && c <= '9'
		if i == 0 && !alpha {
			return false
		}
		if !alpha && !digit && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

// Valid reports whether u holds a parsed URI.
func (u URI) Valid() bool { return u.raw != "" }

// String returns the normalized URI string.
func (u URI) String() string { return u.raw }

// Scheme returns the lowercased URI scheme.
func (u URI) Scheme() string {
	parsed, err := url.Parse(u.raw)
	if err != nil {
		return ""
	}
	return parsed.Scheme
}

// IsFile reports whether the URI uses the file scheme.
func (u URI) IsFile() bool { return u.Scheme() == "file" }

// Path returns the decoded path. For an opaque URI it returns the empty
// string.
func (u URI) Path() string {
	parsed, err := url.Parse(u.raw)
	if err != nil {
		return ""
	}
	return parsed.Path
}

// Query returns the raw query string without the leading question mark.
func (u URI) Query() string {
	parsed, err := url.Parse(u.raw)
	if err != nil {
		return ""
	}
	return parsed.RawQuery
}

// Fragment returns the decoded fragment without the leading hash.
func (u URI) Fragment() string {
	parsed, err := url.Parse(u.raw)
	if err != nil {
		return ""
	}
	return parsed.Fragment
}

// Equal reports whether u and other normalize to the same URI.
func (u URI) Equal(other URI) bool { return u.raw == other.raw }
