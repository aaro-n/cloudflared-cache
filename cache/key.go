package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"
)

// Base key inputs (docs/architecture.md §5, docs/implementation-plan.md §4.1):
//
//	baseKey = SHA-256("v1\n" + host + "\n" + normalizedPort + "\n" +
//	                  scheme + "\n" + escapedPath + "\n" + rawQuery)
//
// The key snapshot must be taken before origin.RoundTrip: cloudflared's
// origin rewrites req.URL/req.Host in place.
const baseKeyVersion = "v1"

const forwardedProtoHeader = "X-Forwarded-Proto"

var (
	errKeyNilRequest       = errors.New("cache: nil request")
	errKeyMissingHost      = errors.New("cache: missing host")
	errKeyInvalidHost      = errors.New("cache: invalid host")
	errKeyInvalidPort      = errors.New("cache: invalid port")
	errKeyInvalidScheme    = errors.New("cache: invalid scheme")
	errKeyInvalidForwarded = errors.New("cache: invalid X-Forwarded-Proto")
	errKeyInvalidPath      = errors.New("cache: invalid path")
	errKeyURLUserInfo      = errors.New("cache: URL userinfo is not cacheable")
)

// requestTarget is the immutable key/rule input snapshot for one request.
// It is built before the origin sees the request.
type requestTarget struct {
	host          string // lowercase host name, without port
	port          string // canonical explicit port, empty when absent
	hasPort       bool
	effectivePort string // explicit port, or the scheme default
	scheme        string // "http" or "https"
	escapedPath   string // URL.EscapedPath(), "/" when empty
	rawQuery      string // unchanged; never logged
}

// baseKey is the normalized object identity. rawQuery is deliberately not
// retained; only its hash is kept for diagnostics/metadata.
type baseKey struct {
	hash      [32]byte
	host      string
	path      string
	queryHash [32]byte
}

func (k baseKey) hex() string { return hex.EncodeToString(k.hash[:]) }

// logHash mirrors the previous 8-byte diagnostic hash length, but now hashes
// the actual normalized base key input instead of method|host|path.
func (k baseKey) logHash() string { return hex.EncodeToString(k.hash[:8]) }

func (t requestTarget) normalizedPort() string {
	if t.hasPort && t.port != defaultPortForScheme(t.scheme) {
		return t.port
	}
	return ""
}

func defaultPortForScheme(scheme string) string {
	if scheme == "http" {
		return "80"
	}
	return "443"
}

// parseRequestTarget validates and normalizes the request authority, scheme,
// escaped path and query. Any error is a safe BYPASS, never a cache hit.
func parseRequestTarget(req *http.Request) (requestTarget, error) {
	if req == nil || req.URL == nil {
		return requestTarget{}, errKeyNilRequest
	}
	if req.URL.Opaque != "" {
		return requestTarget{}, errKeyInvalidPath
	}
	if req.URL.User != nil {
		return requestTarget{}, errKeyURLUserInfo
	}

	authority := req.Host
	if authority == "" {
		authority = req.URL.Host
	}
	host, port, hasPort, err := splitAuthority(authority)
	if err != nil {
		return requestTarget{}, err
	}

	scheme, err := effectiveScheme(req)
	if err != nil {
		return requestTarget{}, err
	}

	path := req.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		return requestTarget{}, errKeyInvalidPath
	}

	effectivePort := port
	if !hasPort {
		effectivePort = defaultPortForScheme(scheme)
	}

	return requestTarget{
		host:          host,
		port:          port,
		hasPort:       hasPort,
		effectivePort: effectivePort,
		scheme:        scheme,
		escapedPath:   path,
		rawQuery:      req.URL.RawQuery,
	}, nil
}

func baseKeyForTarget(t requestTarget) baseKey {
	h := sha256.New()
	h.Write([]byte(baseKeyVersion))
	h.Write([]byte{'\n'})
	writeKeyField := func(s string) {
		h.Write([]byte(s))
		h.Write([]byte{'\n'})
	}
	writeKeyField(t.host)
	writeKeyField(t.normalizedPort())
	writeKeyField(t.scheme)
	writeKeyField(t.escapedPath)
	h.Write([]byte(t.rawQuery))

	var key baseKey
	copy(key.hash[:], h.Sum(nil))
	key.host = t.host
	key.path = t.escapedPath
	key.queryHash = sha256.Sum256([]byte(t.rawQuery))
	return key
}

// effectiveScheme follows the documented priority: a valid single
// X-Forwarded-Proto value, then URL.Scheme, then "https". Ambiguous or invalid
// forwarded values BYPASS rather than silently falling back.
func effectiveScheme(req *http.Request) (string, error) {
	if values, present := req.Header[textproto.CanonicalMIMEHeaderKey(forwardedProtoHeader)]; present {
		if len(values) != 1 {
			return "", errKeyInvalidForwarded
		}
		v := strings.ToLower(trimOWS(values[0]))
		if v == "" || strings.Contains(v, ",") {
			return "", errKeyInvalidForwarded
		}
		switch v {
		case "http", "https":
			return v, nil
		default:
			return "", errKeyInvalidForwarded
		}
	}

	if req.URL != nil {
		switch s := strings.ToLower(strings.TrimSpace(req.URL.Scheme)); s {
		case "":
			return "https", nil
		case "http", "https":
			return s, nil
		default:
			return "", errKeyInvalidScheme
		}
	}
	return "https", nil
}

// splitAuthority parses a Host header / rule host. A missing port is allowed;
// an explicitly invalid port is not.
func splitAuthority(authority string) (host, port string, hasPort bool, err error) {
	if authority == "" {
		return "", "", false, errKeyMissingHost
	}
	if !validAuthorityChars(authority) {
		return "", "", false, errKeyInvalidHost
	}

	if h, p, splitErr := net.SplitHostPort(authority); splitErr == nil {
		if p == "" {
			return "", "", false, errKeyInvalidPort
		}
		p, err = canonicalPort(p)
		if err != nil {
			return "", "", false, err
		}
		if strings.HasPrefix(authority, "[") {
			if ip := net.ParseIP(h); ip == nil || !strings.Contains(h, ":") {
				return "", "", false, errKeyInvalidHost
			}
		}
		h, err = normalizeHostname(h)
		if err != nil {
			return "", "", false, err
		}
		return h, p, true, nil
	}

	if strings.HasPrefix(authority, "[") {
		if !strings.HasSuffix(authority, "]") {
			return "", "", false, errKeyInvalidHost
		}
		h := authority[1 : len(authority)-1]
		if !strings.Contains(h, ":") || net.ParseIP(h) == nil {
			return "", "", false, errKeyInvalidHost
		}
		h, err = normalizeHostname(h)
		if err != nil {
			return "", "", false, err
		}
		return h, "", false, nil
	}
	if strings.Contains(authority, ":") {
		// An unbracketed IPv6 literal or malformed host:port is not a valid
		// Host value for keying.
		return "", "", false, errKeyInvalidHost
	}

	h, err := normalizeHostname(authority)
	if err != nil {
		return "", "", false, err
	}
	return h, "", false, nil
}

// validAuthorityChars rejects controls, whitespace, non-ASCII and characters
// that cannot appear in a host:port authority. Brackets/colon are allowed here
// and validated by splitAuthority.
func validAuthorityChars(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c >= 0x7f {
			return false
		}
		switch c {
		case '/', '\\', '?', '#', '@', ',', ';', '"', '\'', '%', '*':
			return false
		}
	}
	return true
}

// normalizeHostname lowercases DNS names, strips one trailing root dot, and
// renders IP literals in their canonical form. It deliberately does not require
// strict DNS syntax, but rejects empty labels and bracketed input.
func normalizeHostname(host string) (string, error) {
	if host == "" {
		return "", errKeyMissingHost
	}
	if len(host) > 253 {
		return "", errKeyInvalidHost
	}
	if !validAuthorityChars(host) || strings.ContainsAny(host, "[]") {
		return "", errKeyInvalidHost
	}
	if ip := net.ParseIP(host); ip != nil {
		return strings.ToLower(ip.String()), nil
	}

	host = strings.TrimSuffix(host, ".")
	if host == "" {
		return "", errKeyInvalidHost
	}
	if ip := net.ParseIP(host); ip != nil {
		return strings.ToLower(ip.String()), nil
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" {
			return "", errKeyInvalidHost
		}
	}
	return strings.ToLower(host), nil
}

func canonicalPort(port string) (string, error) {
	if port == "" {
		return "", errKeyInvalidPort
	}
	for i := 0; i < len(port); i++ {
		if port[i] < '0' || port[i] > '9' {
			return "", errKeyInvalidPort
		}
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", errKeyInvalidPort
	}
	return strconv.Itoa(n), nil
}
