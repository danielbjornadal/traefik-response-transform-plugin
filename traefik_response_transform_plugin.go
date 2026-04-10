package traefik_response_transform_plugin

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
)

// Config holds the middleware configuration.
type Config struct {
	Rewrites        []RewriteRule `json:"rewrites,omitempty" yaml:"rewrites,omitempty"`
	LastModified    bool          `json:"lastModified,omitempty" yaml:"lastModified,omitempty"`
	Monitoring      Monitoring    `json:"monitoring,omitempty" yaml:"monitoring,omitempty"`
	ResponseHeaders []HeaderRule  `json:"responseHeaders,omitempty" yaml:"responseHeaders,omitempty"`
}

// RewriteRule is a single regex replacement applied to the decoded response body.
type RewriteRule struct {
	Regex       string `json:"regex" yaml:"regex"`
	Replacement string `json:"replacement" yaml:"replacement"`
}

// Monitoring limits which responses are transformed (request method + response Content-Type + encoding).
type Monitoring struct {
	Methods []string `json:"methods,omitempty" yaml:"methods,omitempty"`
	Types   []string `json:"types,omitempty" yaml:"types,omitempty"`
}

// HeaderRule is an ordered response header mutation.
type HeaderRule struct {
	Name   string `json:"name" yaml:"name"`
	Value  string `json:"value,omitempty" yaml:"value,omitempty"`
	Action string `json:"action" yaml:"action"` // set, add, remove
}

// CreateConfig returns defaults aligned with common HTML GET rewriting use cases.
func CreateConfig() *Config {
	return &Config{
		LastModified: false,
		Monitoring: Monitoring{
			Methods: []string{http.MethodGet},
			Types:   []string{"text/html"},
		},
	}
}

type compiledRewrite struct {
	re          *regexp.Regexp
	replacement []byte
}

type middleware struct {
	next            http.Handler
	rewrites        []compiledRewrite
	lastModified    bool
	monitoring      Monitoring
	responseHeaders []HeaderRule
}

// New constructs the middleware. Regex patterns are compiled during initialization.
func New(_ context.Context, next http.Handler, cfg *Config, _ string) (http.Handler, error) {
	if cfg == nil {
		cfg = CreateConfig()
	}
	cfg.applyDefaults()

	var compiled []compiledRewrite
	for i, rw := range cfg.Rewrites {
		re, err := regexp.Compile(rw.Regex)
		if err != nil {
			return nil, fmt.Errorf("rewrites[%d]: compile %q: %w", i, rw.Regex, err)
		}
		compiled = append(compiled, compiledRewrite{
			re:          re,
			replacement: []byte(rw.Replacement),
		})
	}

	for i, hr := range cfg.ResponseHeaders {
		switch strings.ToLower(strings.TrimSpace(hr.Action)) {
		case "set", "add", "remove":
		default:
			return nil, fmt.Errorf("responseHeaders[%d]: invalid action %q (want set, add, or remove)", i, hr.Action)
		}
		if strings.TrimSpace(hr.Name) == "" {
			return nil, fmt.Errorf("responseHeaders[%d]: empty name", i)
		}
	}

	return &middleware{
		next:            next,
		rewrites:        compiled,
		lastModified:    cfg.LastModified,
		monitoring:      cfg.Monitoring,
		responseHeaders: append([]HeaderRule(nil), cfg.ResponseHeaders...),
	}, nil
}

func (c *Config) applyDefaults() {
	if len(c.Monitoring.Methods) == 0 {
		c.Monitoring.Methods = []string{http.MethodGet}
	}
	if len(c.Monitoring.Types) == 0 {
		c.Monitoring.Types = []string{"text/html"}
	}
}

func (m *middleware) ServeHTTP(rw http.ResponseWriter, req *http.Request) {
	if isWebSocket(req) {
		m.next.ServeHTTP(rw, req)
		return
	}
	if !methodMatches(req.Method, m.monitoring.Methods) {
		m.next.ServeHTTP(rw, req)
		return
	}
	if len(m.rewrites) == 0 && len(m.responseHeaders) == 0 {
		m.next.ServeHTTP(rw, req)
		return
	}

	reqClone := cloneRequestPreferredEncoding(req)

	rec := httptest.NewRecorder()
	m.next.ServeHTTP(rec, reqClone)

	if !m.responseMatchesMonitoring(rec) {
		copyRecorderResponse(rw, rec)
		return
	}

	raw := rec.Body.Bytes()
	enc := rec.Header().Get("Content-Encoding")

	hasRewrites := len(m.rewrites) > 0
	hasHeaderRules := len(m.responseHeaders) > 0

	if !hasRewrites && !hasHeaderRules {
		copyRecorderResponse(rw, rec)
		return
	}

	out := raw
	if hasRewrites {
		if !encodingSupported(enc) {
			log.Printf("traefik_response_transform_plugin: unsupported Content-Encoding %q, passing response through", enc)
			copyRecorderResponse(rw, rec)
			return
		}
		decoded, err := decodeBody(raw, enc)
		if err != nil {
			log.Printf("traefik_response_transform_plugin: decode body: %v", err)
			copyRecorderResponse(rw, rec)
			return
		}
		for _, cr := range m.rewrites {
			decoded = cr.re.ReplaceAll(decoded, cr.replacement)
		}
		encoded, err := encodeBody(decoded, enc)
		if err != nil {
			log.Printf("traefik_response_transform_plugin: encode body: %v", err)
			copyRecorderResponse(rw, rec)
			return
		}
		out = encoded
	}

	h := cloneHeader(rec.Header())
	h.Del("Content-Length")
	h.Del("Transfer-Encoding")
	if !m.lastModified {
		h.Del("Last-Modified")
	}
	h.Set("Content-Length", fmt.Sprintf("%d", len(out)))
	applyHeaderRules(h, m.responseHeaders)

	writeHeadersAndBody(rw, rec.Code, h, out)
}

func writeHeadersAndBody(rw http.ResponseWriter, code int, h http.Header, body []byte) {
	for k, vv := range h {
		for _, v := range vv {
			rw.Header().Add(k, v)
		}
	}
	rw.WriteHeader(code)
	if _, err := rw.Write(body); err != nil {
		log.Printf("traefik_response_transform_plugin: write body: %v", err)
	}
}

func applyHeaderRules(h http.Header, rules []HeaderRule) {
	for _, rule := range rules {
		name := http.CanonicalHeaderKey(strings.TrimSpace(rule.Name))
		switch strings.ToLower(strings.TrimSpace(rule.Action)) {
		case "set":
			h.Set(name, rule.Value)
		case "add":
			h.Add(name, rule.Value)
		case "remove":
			h.Del(name)
		}
	}
}

func cloneHeader(src http.Header) http.Header {
	dst := make(http.Header, len(src))
	for k, vv := range src {
		cp := append([]string(nil), vv...)
		dst[k] = cp
	}
	return dst
}

func copyRecorderResponse(dst http.ResponseWriter, rec *httptest.ResponseRecorder) {
	for k, vv := range rec.Header() {
		for _, v := range vv {
			dst.Header().Add(k, v)
		}
	}
	dst.WriteHeader(rec.Code)
	if rec.Body != nil {
		if _, err := dst.Write(rec.Body.Bytes()); err != nil {
			log.Printf("traefik_response_transform_plugin: copy response: %v", err)
		}
	}
}

func (m *middleware) responseMatchesMonitoring(rec *httptest.ResponseRecorder) bool {
	ct := rec.Header().Get("Content-Type")
	if !contentTypeMatches(ct, m.monitoring.Types) {
		return false
	}
	enc := rec.Header().Get("Content-Encoding")
	return encodingSupported(enc)
}

func cloneRequestPreferredEncoding(req *http.Request) *http.Request {
	c := req.Clone(req.Context())
	// Prefer encodings we can decode/re-encode after rewriting.
	c.Header.Set("Accept-Encoding", "gzip, deflate, identity")
	return c
}

func isWebSocket(req *http.Request) bool {
	return strings.EqualFold(req.Header.Get("Upgrade"), "websocket")
}

func methodMatches(method string, allowed []string) bool {
	for _, m := range allowed {
		if strings.EqualFold(strings.TrimSpace(m), method) {
			return true
		}
	}
	return false
}

func contentTypeMatches(ct string, types []string) bool {
	ctl := strings.ToLower(ct)
	for _, t := range types {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if strings.Contains(ctl, strings.ToLower(t)) {
			return true
		}
	}
	return false
}
