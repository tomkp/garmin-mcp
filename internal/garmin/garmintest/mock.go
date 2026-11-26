// Package garmintest is a fake Garmin Personal API for tests.
package garmintest

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/tomkp/garmin-mcp/internal/config"
)

// APIKey is the key the mock accepts.
const APIKey = "test-personal-api-key"

// Request is a recorded API request.
type Request struct {
	Path   string
	Query  url.Values
	Header http.Header
}

// Handler answers an API request with a status and a JSON body ([]byte is sent as it is).
type Handler func(r Request) (int, any)

// Mock serves the token endpoint and whatever paths have handlers. Every data request
// needs a bearer token the mock issued; other paths return 404.
type Mock struct {
	Server *httptest.Server
	// TokenLife is how long issued tokens last (default 24 hours).
	TokenLife time.Duration

	mu        sync.Mutex
	requests  []Request
	handlers  map[string]Handler
	tokens    map[string]bool
	exchanges int
}

// New starts a mock.
func New() *Mock {
	m := &Mock{TokenLife: 24 * time.Hour, handlers: map[string]Handler{}, tokens: map[string]bool{}}
	m.Server = httptest.NewServer(http.HandlerFunc(m.serve))
	return m
}

// Close stops the mock.
func (m *Mock) Close() { m.Server.Close() }

// Config returns settings that point a client at the mock, with the token cached in dir.
func (m *Mock) Config(dir string) config.Garmin {
	return config.Garmin{APIURL: m.Server.URL, APIKey: APIKey, TokenFile: dir + "/token.json", Timeout: 5 * time.Second, UserAgent: "garmin-mcp/test"}
}

// Handle answers GETs of path with fn.
func (m *Mock) Handle(path string, fn Handler) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.handlers[path] = fn
}

// JSON answers GETs of path with a fixed body.
func (m *Mock) JSON(path string, body any) {
	m.Handle(path, func(Request) (int, any) { return 200, body })
}

// Requests returns the data requests seen so far.
func (m *Mock) Requests() []Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Request(nil), m.requests...)
}

// Exchanges is how many times the key was exchanged for a token.
func (m *Mock) Exchanges() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.exchanges
}

// Revoke makes every token issued so far stop working.
func (m *Mock) Revoke() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tokens = map[string]bool{}
}

// JWT builds an unsigned token expiring at exp, as Garmin's are read: only exp matters.
func JWT(exp time.Time, id int) string {
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	return enc(map[string]any{"alg": "none"}) + "." + enc(map[string]any{"exp": exp.Unix(), "jti": id}) + ".sig"
}

func (m *Mock) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/personalapitoken-service/personal-api/personal-api-key/token" {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "ApiKey "+APIKey {
			http.Error(w, `{"message":"Invalid API key"}`, http.StatusUnauthorized)
			return
		}
		m.mu.Lock()
		m.exchanges++
		tok := JWT(time.Now().Add(m.TokenLife), m.exchanges)
		m.tokens[tok] = true
		m.mu.Unlock()
		fmt.Fprint(w, tok+"\n")
		return
	}
	m.mu.Lock()
	ok := m.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	fn := m.handlers[r.URL.Path]
	req := Request{Path: r.URL.Path, Query: r.URL.Query(), Header: r.Header.Clone()}
	if ok {
		m.requests = append(m.requests, req)
	}
	m.mu.Unlock()
	switch {
	case r.Method != http.MethodGet:
		http.Error(w, "the Personal API is read-only", http.StatusMethodNotAllowed)
	case !ok:
		http.Error(w, `{"message":"Unauthorized"}`, http.StatusUnauthorized)
	case fn == nil:
		http.Error(w, `{"message":"Not found"}`, http.StatusNotFound)
	default:
		status, body := fn(req)
		if raw, isRaw := body.([]byte); isRaw {
			w.Header().Set("Content-Type", "application/zip")
			w.WriteHeader(status)
			_, _ = w.Write(raw)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if body != nil {
			_ = json.NewEncoder(w).Encode(body)
		}
	}
}
