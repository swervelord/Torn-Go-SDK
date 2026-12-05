// Package torntest helps you test code that uses the Torn SDK without an API
// key or network: a virtual clock that satisfies torn.Scheduler, a scripted
// http.RoundTripper that records requests, and fixture loading.
//
//	clock := torntest.NewClock(time.Unix(0, 0))
//	mock := torntest.NewTransport(torntest.JSON(200, map[string]any{"profile": map[string]any{"id": 1}}))
//	client, _ := torn.NewClient(torn.Config{
//		APIKeys:    []string{"test-key"},
//		HTTPClient: &http.Client{Transport: mock},
//		Scheduler:  clock,
//		Jitter:     torn.JitterNone,
//	})
package torntest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// Clock is a virtual torn.Scheduler: Sleep advances time instantly.
type Clock struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

// NewClock returns a clock starting at start.
func NewClock(start time.Time) *Clock { return &Clock{now: start} }

// Now returns the virtual time.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Sleep advances the virtual time by d unless ctx is already done.
func (c *Clock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if d > 0 {
		c.now = c.now.Add(d)
	}
	c.sleeps = append(c.sleeps, d)
	return nil
}

// Advance moves the clock forward without recording a sleep.
func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// Sleeps returns every requested sleep in order.
func (c *Clock) Sleeps() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.sleeps...)
}

// Response is one scripted reply. Err simulates a network failure.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
	Err    error
}

// JSON returns a response whose body is v encoded as JSON (a string or
// []byte body is sent verbatim).
func JSON(status int, v any) Response {
	var body []byte
	switch b := v.(type) {
	case []byte:
		body = b
	case string:
		body = []byte(b)
	default:
		var err error
		if body, err = json.Marshal(v); err != nil {
			panic(err)
		}
	}
	return Response{Status: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: body}
}

// TornError returns a Torn error envelope {"error":{"code":code,"error":message}}.
func TornError(code int, message string) Response {
	return JSON(200, map[string]any{"error": map[string]any{"code": code, "error": message}})
}

// NetworkError returns a response that fails as a transport error.
func NetworkError() Response { return Response{Err: errors.New("torntest: simulated network failure")} }

// Request is a recorded request.
type Request struct {
	Method string
	URL    *url.URL
	Header http.Header
	// At is the clock time of the send when the transport has a Clock.
	At time.Time
}

// Auth returns the key the request authenticated with: the Authorization
// "ApiKey" header (the SDK never puts keys in URLs), falling back to a key
// query parameter for other clients.
func (r Request) Auth() string {
	if h := r.Header.Get("Authorization"); h != "" {
		return strings.TrimPrefix(h, "ApiKey ")
	}
	return r.URL.Query().Get("key")
}

// String describes the request without its key.
func (r Request) String() string {
	q := r.URL.Query()
	q.Del("key")
	return r.Method + " " + r.URL.Path + "?" + q.Encode()
}

// GoString describes the request without its key.
func (r Request) GoString() string { return r.String() }

// Format describes the request without its key for every fmt verb.
func (r Request) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(r.String())) }

// Transport is a scripted http.RoundTripper. Responses are returned in order;
// Handler, when set, answers instead. It records every request.
type Transport struct {
	mu        sync.Mutex
	responses []Response
	requests  []Request
	// Handler answers requests when set.
	Handler func(*http.Request) Response
	// Clock stamps recorded requests when set.
	Clock *Clock
}

// NewTransport returns a transport answering with responses in order.
func NewTransport(responses ...Response) *Transport {
	return &Transport{responses: responses}
}

// Push appends scripted responses.
func (t *Transport) Push(responses ...Response) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.responses = append(t.responses, responses...)
}

// RoundTrip records the request and returns the next scripted response.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.mu.Lock()
	rec := Request{Method: req.Method, URL: req.URL, Header: req.Header.Clone()}
	if t.Clock != nil {
		rec.At = t.Clock.Now()
	}
	t.requests = append(t.requests, rec)
	var r Response
	switch {
	case t.Handler != nil:
		h := t.Handler
		t.mu.Unlock()
		r = h(req)
		t.mu.Lock()
	case len(t.responses) > 0:
		r = t.responses[0]
		t.responses = t.responses[1:]
	default:
		t.mu.Unlock()
		return nil, fmt.Errorf("torntest: unexpected request %s", rec)
	}
	t.mu.Unlock()
	if r.Err != nil {
		return nil, r.Err
	}
	if r.Status == 0 {
		r.Status = 200
	}
	h := r.Header.Clone()
	if h == nil {
		h = http.Header{}
	}
	return &http.Response{StatusCode: r.Status, Status: http.StatusText(r.Status), Header: h, Body: io.NopCloser(bytes.NewReader(r.Body)), Request: req}, nil
}

// Requests returns the recorded requests.
func (t *Transport) Requests() []Request {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]Request(nil), t.requests...)
}

// Remaining returns the number of unused scripted responses.
func (t *Transport) Remaining() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.responses)
}

// AssertSent fails tb unless exactly n requests were sent and every scripted
// response was used.
func (t *Transport) AssertSent(tb testing.TB, n int) {
	tb.Helper()
	if got := len(t.Requests()); got != n || t.Remaining() != 0 {
		tb.Fatalf("torntest: sent %d requests (want %d), %d scripted responses unused", got, n, t.Remaining())
	}
}

// LoadFixture reads a JSON fixture and verifies it is valid JSON.
func LoadFixture(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if !json.Valid(b) {
		return nil, fmt.Errorf("torntest: %s is not valid JSON", path)
	}
	return b, nil
}

// MustFixture loads a fixture or fails tb.
func MustFixture(tb testing.TB, path string) []byte {
	tb.Helper()
	b, err := LoadFixture(path)
	if err != nil {
		tb.Fatal(err)
	}
	return b
}

// Set moves the clock to t without recording a sleep.
func (c *Clock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}

// WithHeader returns a copy of r with a response header set (for example
// Retry-After).
func (r Response) WithHeader(name, value string) Response {
	h := r.Header.Clone()
	if h == nil {
		h = http.Header{}
	}
	h.Set(name, value)
	r.Header = h
	return r
}

// Fixture returns a response whose body is the content of a fixture file. A
// file that cannot be read becomes a network error naming the file, so the
// test fails at the request.
func Fixture(status int, path string) Response {
	b, err := os.ReadFile(path)
	if err != nil {
		return Response{Err: fmt.Errorf("torntest: fixture %s: %w", path, err)}
	}
	r := JSON(status, b)
	if !json.Valid(b) {
		r.Header.Set("Content-Type", "text/plain")
	}
	return r
}

// redactedHeader copies h with the Authorization value reduced to "ApiKey ***"
// plus at most the last four key characters.
func redactedHeader(h http.Header) http.Header {
	out := h.Clone()
	if out == nil {
		return http.Header{}
	}
	if v := out.Get("Authorization"); v != "" {
		key := strings.TrimPrefix(v, "ApiKey ")
		hint := "***"
		if len(key) >= 8 {
			hint += key[len(key)-4:]
		}
		out.Set("Authorization", "ApiKey "+hint)
	}
	return out
}

// MarshalJSON encodes the request without its key: the URL has no key
// parameter and the Authorization header is redacted.
func (r Request) MarshalJSON() ([]byte, error) {
	u := ""
	if r.URL != nil {
		c := *r.URL
		q := c.Query()
		q.Del("key")
		c.RawQuery = q.Encode()
		u = c.String()
	}
	return json.Marshal(struct {
		Method string      `json:"method"`
		URL    string      `json:"url"`
		Header http.Header `json:"header"`
		At     time.Time   `json:"at,omitempty"`
	}{r.Method, u, redactedHeader(r.Header), r.At})
}

// Request returns recorded request i (0-based) or fails tb.
func (t *Transport) Request(tb testing.TB, index int) Request {
	tb.Helper()
	reqs := t.Requests()
	if index < 0 || index >= len(reqs) {
		tb.Fatalf("torntest: request %d not sent (%d sent)", index, len(reqs))
	}
	return reqs[index]
}

// AssertRequest fails tb unless request index (0-based) was sent to path
// (the URL path, e.g. "/v2/user/profile").
func (t *Transport) AssertRequest(tb testing.TB, index int, path string) {
	tb.Helper()
	if got := t.Request(tb, index).URL.Path; got != path {
		tb.Fatalf("torntest: request %d path %s, want %s", index, got, path)
	}
}

// AssertQuery fails tb unless request index carries every query parameter of
// subset with the same value; other parameters are ignored.
func (t *Transport) AssertQuery(tb testing.TB, index int, subset map[string]string) {
	tb.Helper()
	q := t.Request(tb, index).URL.Query()
	for k, v := range subset {
		if !q.Has(k) || q.Get(k) != v {
			tb.Fatalf("torntest: request %d query %s=%q, want %q", index, k, q.Get(k), v)
		}
	}
}

// LoadTextFixture reads a fixture as text (CSV responses, raw bodies).
func LoadTextFixture(path string) (string, error) {
	b, err := os.ReadFile(path)
	return string(b), err
}

// LoadJSONFixture reads a JSON fixture and decodes it into T.
func LoadJSONFixture[T any](path string) (T, error) {
	var out T
	b, err := LoadFixture(path)
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(b, &out)
	return out, err
}
