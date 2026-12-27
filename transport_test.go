package iotahub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testSecret = "s3cretvalue"
	testKey    = "iotahub_abc123_" + testSecret
)

var uuid4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// recorded is one request a test server received.
type recorded struct {
	Method, Path     string
	Query            string
	Header           http.Header
	Body             []byte
	ContentLength    int64
	TransferEncoding []string
}

func (r recorded) call() string { return r.Method + " " + strings.TrimPrefix(r.Path, apiPrefix) }

// testServer records every request before handing it to a handler.
type testServer struct {
	*httptest.Server
	mu   sync.Mutex
	seen []recorded
}

func (s *testServer) requests() []recorded {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.seen)
}

func (s *testServer) calls() []string {
	var calls []string
	for _, r := range s.requests() {
		calls = append(calls, r.call())
	}
	return calls
}

func serve(t *testing.T, handler func(http.ResponseWriter, *http.Request, recorded)) *testServer {
	t.Helper()
	s := &testServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		request := recorded{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Clone(), body, r.ContentLength, r.TransferEncoding}
		s.mu.Lock()
		s.seen = append(s.seen, request)
		s.mu.Unlock()
		handler(w, r, request)
	}))
	t.Cleanup(s.Close)
	return s
}

// answer is one canned response.
type answer struct {
	status int
	body   string
	header map[string]string
}

func (a answer) write(w http.ResponseWriter) {
	for name, value := range a.header {
		w.Header().Set(name, value)
	}
	w.WriteHeader(a.status)
	io.WriteString(w, a.body)
}

// problem is an API error with the given code.
func problem(status int, code string) answer {
	return answer{status: status, body: `{"code":"` + code + `","message":"No."}`}
}

// serveAnswers gives the answers in order and then repeats the last one.
func serveAnswers(t *testing.T, answers ...answer) *testServer {
	t.Helper()
	var mu sync.Mutex
	next := 0
	return serve(t, func(w http.ResponseWriter, _ *http.Request, _ recorded) {
		mu.Lock()
		a := answers[min(next, len(answers)-1)]
		next++
		mu.Unlock()
		a.write(w)
	})
}

// newTestClient returns a client that records its sleeps instead of sleeping.
func newTestClient(t *testing.T, baseURL string, options ...Option) (*Client, *[]time.Duration) {
	t.Helper()
	c, err := New(testKey, append([]Option{WithBaseURL(baseURL)}, options...)...)
	if err != nil {
		t.Fatal(err)
	}
	slept := &[]time.Duration{}
	c.sleep = func(ctx context.Context, d time.Duration) error {
		*slept = append(*slept, d)
		return ctx.Err()
	}
	return c, slept
}

// observationJSON is an observation with every field the API requires, plus
// the given ones.
func observationJSON(fields map[string]any) string {
	observation := map[string]any{
		"observation_id":    "obs-1",
		"submission_status": "draft",
		"created_at":        "2026-01-01T00:00:00Z",
		"updated_at":        "2026-01-01T00:00:00Z",
		"version":           1,
		"observer_user_id":  "user-1",
		"metadata":          map[string]any{},
	}
	maps.Copy(observation, fields)
	data, err := json.Marshal(observation)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func wantError(t *testing.T, err error, code string) *Error {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("error is %T (%v), want *Error with code %s", err, err, code)
	}
	if e.Code != code {
		t.Fatalf("code = %s (%v), want %s", e.Code, err, code)
	}
	if e.Details == nil {
		t.Error("Details is nil")
	}
	return e
}

// wantCanceled checks the error of a call its context stopped. The connection
// is not at fault, so the hint must not blame it.
func wantCanceled(t *testing.T, err error) *Error {
	t.Helper()
	if !errors.Is(err, context.Canceled) {
		t.Errorf("errors.Is(err, context.Canceled) is false for: %v", err)
	}
	e := wantError(t, err, CodeTransportError)
	if strings.Contains(strings.ToLower(e.Hint), "connection") {
		t.Errorf("hint = %q", e.Hint)
	}
	return e
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func withTransport(f roundTripFunc) Option { return WithHTTPClient(&http.Client{Transport: f}) }

func seconds(values ...float64) []time.Duration {
	var out []time.Duration
	for _, v := range values {
		out = append(out, time.Duration(v*float64(time.Second)))
	}
	return out
}

func TestNewAPIKey(t *testing.T) {
	for _, test := range []struct{ name, key, code string }{
		{"plain", testKey, ""},
		{"surrounding whitespace", " \t" + testKey + "\r\n", ""},
		{"empty", "", CodeMissingAPIKey},
		{"only whitespace", " \n", CodeMissingAPIKey},
		{"inner space", "iotahub_abc " + testSecret, CodeInvalidConfig},
		{"inner newline", "iotahub_abc\n" + testSecret, CodeInvalidConfig},
		{"DEL", testKey + "\x7f_", CodeInvalidConfig},
		{"non-ASCII", testKey + "é", CodeInvalidConfig},
		{"invalid UTF-8", testKey + "\xff", CodeInvalidConfig},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, err := New(test.key)
			if test.code == "" {
				if err != nil {
					t.Fatal(err)
				}
				if c.apiKey != testKey {
					t.Errorf("key = %q, want it trimmed", c.apiKey)
				}
				return
			}
			e := wantError(t, err, test.code)
			if text := fmt.Sprintf("%v %+v %#v %v", err, e, e, e.Details); strings.Contains(text, testSecret) {
				t.Errorf("the error shows the key: %s", text)
			}
		})
	}
}

func TestNewBaseURL(t *testing.T) {
	for _, test := range []struct{ in, want string }{ // an empty want means invalid_config
		{"https://api.example.org", "https://api.example.org"},
		{"https://api.example.org///", "https://api.example.org"},
		{"https://api.example.org/public/v1", "https://api.example.org"},
		{"https://api.example.org//public/v1//", "https://api.example.org"},
		{"https://api.example.org/dev/api/public/v1/", "https://api.example.org/dev/api"},
		{"https://api.example.org/public/v1/public/v1", "https://api.example.org/public/v1"},
		{"http://localhost:8000", "http://localhost:8000"},
		{"http://127.0.0.1:8000/", "http://127.0.0.1:8000"},
		{"http://[::1]:8000", "http://[::1]:8000"},
		{"http://api.example.org", ""},
		{"http://localhost.example.org", ""},
		{"http://localhost@example.org", ""},
		{"ftp://localhost", ""},
		{"api.example.org", ""},
		{"https://", ""},
		{"/public/v1", ""},
	} {
		t.Run(test.in, func(t *testing.T) {
			c, err := New(testKey, WithBaseURL(test.in))
			if test.want == "" {
				wantError(t, err, CodeInvalidConfig)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.baseURL != test.want {
				t.Errorf("base URL = %q, want %q", c.baseURL, test.want)
			}
		})
	}

	c, err := New(testKey)
	if err != nil {
		t.Fatal(err)
	}
	if c.baseURL != "https://api.iota-hub.com" {
		t.Errorf("default base URL = %q", c.baseURL)
	}
}

func TestUserAgent(t *testing.T) {
	library := "iota-hub-go/" + Version
	for _, test := range []struct {
		name    string
		options []Option
		want    string // empty means invalid_config
	}{
		{"default", nil, library},
		{"custom", []Option{WithUserAgent(" GoPyOTE/1.4.0\r\n")}, "GoPyOTE/1.4.0"},
		{"blank", []Option{WithUserAgent(" ")}, library}, // every request identifies the client
		{"inner newline", []Option{WithUserAgent("GoPyOTE\nX-Other: 1")}, ""},
		{"DEL", []Option{WithUserAgent("GoPyOTE\x7f/1")}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.want == "" {
				_, err := New(testKey, test.options...)
				wantError(t, err, CodeInvalidConfig)
				return
			}
			hub := serveAnswers(t, answer{status: 200, body: observationJSON(nil)})
			c, _ := newTestClient(t, hub.URL, test.options...)
			if _, err := c.GetObservation(t.Context(), "obs-1"); err != nil {
				t.Fatal(err)
			}
			if got := hub.requests()[0].Header.Get("User-Agent"); got != test.want {
				t.Errorf("User-Agent = %q, want %q", got, test.want)
			}
		})
	}
}

func TestClientFormattingHidesKey(t *testing.T) {
	c, _ := newTestClient(t, "https://api.example.org")
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		for name, value := range map[string]any{
			"Client": *c, "*Client": c, "struct with *Client": struct{ C *Client }{c},
		} {
			if text := fmt.Sprintf(verb, value); strings.Contains(text, testSecret) {
				t.Errorf("%s of %s shows the key: %s", verb, name, text)
			}
		}
	}
}

func TestRequestHeaders(t *testing.T) {
	hub := serveAnswers(t, answer{status: 200, body: observationJSON(nil)})
	c, _ := newTestClient(t, hub.URL+"/dev/api/public/v1/")
	if _, err := c.FinalizeFileUpload(t.Context(), "obs-1", SlotLog, FinalizeUploadRequest{"k", "a.txt"}, ""); err != nil {
		t.Fatal(err)
	}
	r := hub.requests()[0]
	if want := "/dev/api/public/v1/observations/obs-1/files/log/upload/finalize"; r.Path != want {
		t.Errorf("path = %s, want %s", r.Path, want)
	}
	for name, want := range map[string]string{
		"X-API-Key": testKey, "Accept": "application/json", "Content-Type": "application/json", "Authorization": "",
	} {
		if got := r.Header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

// Each method makes the right call, escapes its path segments and sends an
// idempotency key if the operation takes one.
func TestOperations(t *testing.T) {
	const (
		target = `{"slot":"report","filename":"a.xlsx","upload_url":"https://s3.example.org","fields":{},"file_key":"k"}`
		id     = "a/b c"
		prefix = "/observations/a%2Fb%20c"
	)
	observation := observationJSON(nil)
	ctx := t.Context()
	for _, test := range []struct {
		call, body, answer string
		takesKey           bool
		do                 func(c *Client, key string) error
	}{
		{"POST /observations/drafts", `{"files":[],"auto_submit_when_clean":false}`, `{"observation":` + observation + `,"uploads":[]}`, true,
			func(c *Client, key string) error {
				_, err := c.CreateDraft(ctx, DraftCreateRequest{}, key)
				return err
			}},
		{"POST " + prefix + "/finalize", "", observation, true,
			func(c *Client, key string) error { _, err := c.FinalizeDraft(ctx, id, key); return err }},
		{"GET " + prefix, "", observation, false,
			func(c *Client, _ string) error { _, err := c.GetObservation(ctx, id); return err }},
		{"DELETE " + prefix, "", "", false,
			func(c *Client, _ string) error { return c.DeleteDraft(ctx, id) }},
		{"POST " + prefix + "/files/log/upload/init", `{"filename":"a.txt","sha256":"x"}`, target, false,
			func(c *Client, _ string) error {
				_, err := c.InitFileUpload(ctx, id, SlotLog, InitUploadRequest{"a.txt", "x"})
				return err
			}},
		{"POST " + prefix + "/files/log/upload/finalize", `{"file_key":"k","filename":"a.txt"}`, observation, true,
			func(c *Client, key string) error {
				_, err := c.FinalizeFileUpload(ctx, id, SlotLog, FinalizeUploadRequest{"k", "a.txt"}, key)
				return err
			}},
		{"DELETE " + prefix + "/files/log", "", observation, false,
			func(c *Client, _ string) error { _, err := c.DeleteFile(ctx, id, SlotLog); return err }},
		{"POST " + prefix + "/attachments/upload/init", `{"filename":"a.png"}`, target, false,
			func(c *Client, _ string) error {
				_, err := c.InitAttachmentUpload(ctx, id, InitUploadRequest{Filename: "a.png"})
				return err
			}},
		{"POST " + prefix + "/attachments/upload/finalize", `{"attachment_id":"at","file_key":"k","filename":"a.png"}`, observation, true,
			func(c *Client, key string) error {
				_, err := c.FinalizeAttachmentUpload(ctx, id, FinalizeAttachmentRequest{"at", "k", "a.png"}, key)
				return err
			}},
		{"DELETE " + prefix + "/attachments/at", "", observation, false,
			func(c *Client, _ string) error { _, err := c.DeleteAttachment(ctx, id, "at"); return err }},
	} {
		for _, key := range []string{"the-key", ""} {
			if key == "" && !test.takesKey {
				continue
			}
			t.Run(fmt.Sprintf("%s key %q", test.call, key), func(t *testing.T) {
				status := 200
				if test.answer == "" {
					status = 204
				}
				// The first answer makes the client try again.
				hub := serveAnswers(t, answer{status: 503}, answer{status: status, body: test.answer})
				c, _ := newTestClient(t, hub.URL)
				if err := test.do(c, key); err != nil {
					t.Fatal(err)
				}
				requests := hub.requests()
				if len(requests) != 2 {
					t.Fatalf("made %d attempts, want 2", len(requests))
				}
				sent := requests[0].Header.Get("Idempotency-Key")
				for _, r := range requests {
					if r.call() != test.call || string(r.Body) != test.body {
						t.Errorf("sent %s %s, want %s %s", r.call(), r.Body, test.call, test.body)
					}
					if got := r.Header.Get("Idempotency-Key"); got != sent {
						t.Errorf("the retry changed the idempotency key from %q to %q", sent, got)
					}
				}
				switch {
				case !test.takesKey:
					if sent != "" {
						t.Errorf("Idempotency-Key = %q, want none", sent)
					}
				case key == "":
					if !uuid4.MatchString(sent) {
						t.Errorf("Idempotency-Key = %q, want a new UUID4", sent)
					}
				case sent != key:
					t.Errorf("Idempotency-Key = %q, want %q", sent, key)
				}
			})
		}
	}
}

func TestRetriesBackOffAndEnd(t *testing.T) {
	for _, status := range []int{429, 500, 502, 503, 504} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			hub := serveAnswers(t, problem(status, "broken"))
			c, slept := newTestClient(t, hub.URL)
			_, err := c.FinalizeDraft(t.Context(), "obs-1", "the-key")
			if e := wantError(t, err, "broken"); e.Status != status {
				t.Errorf("Status = %d", e.Status)
			}
			if want := seconds(0.5, 1, 2, 4); !slices.Equal(*slept, want) {
				t.Errorf("slept %v, want %v", *slept, want)
			}
			if n := len(hub.requests()); n != 5 {
				t.Errorf("made %d attempts, want 5", n)
			}
			for i, r := range hub.requests() {
				if got := r.Header.Get("Idempotency-Key"); got != "the-key" {
					t.Errorf("attempt %d: Idempotency-Key = %q", i, got)
				}
			}
		})
	}
}

func TestOther4xxIsNotRetried(t *testing.T) {
	for _, status := range []int{400, 401, 403, 404, 409, 422} {
		refused := problem(status, "refused")
		refused.header = map[string]string{"Retry-After": "1"}
		hub := serveAnswers(t, refused)
		c, slept := newTestClient(t, hub.URL)
		_, err := c.FinalizeDraft(t.Context(), "obs-1", "")
		wantError(t, err, "refused")
		if n := len(hub.requests()); n != 1 || len(*slept) != 0 {
			t.Errorf("%d: made %d attempts and slept %v, want one attempt", status, n, *slept)
		}
	}
}

// A lost answer can leave the first call running. Only then is it worth
// asking again, and only with the same key.
func TestConcurrentOperation(t *testing.T) {
	running := problem(409, "concurrent_operation")
	done := answer{status: 200, body: observationJSON(nil)}
	finalize := func(c *Client) error { _, err := c.FinalizeDraft(context.Background(), "obs-1", "the-key"); return err }
	get := func(c *Client) error { _, err := c.GetObservation(context.Background(), "obs-1"); return err }
	for _, test := range []struct {
		name     string
		do       func(*Client) error
		answers  []answer
		attempts int
		ok       bool
	}{
		{"first attempt", finalize, []answer{running, done}, 1, false},
		{"after a failure", finalize, []answer{{status: 503}, running, running, done}, 4, true},
		{"never finishes", finalize, []answer{{status: 503}, running}, 5, false},
		{"no key", get, []answer{{status: 503}, running, done}, 2, false},
		{"other conflict", finalize, []answer{{status: 503}, problem(409, "upload_missing"), done}, 2, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			hub := serveAnswers(t, test.answers...)
			c, _ := newTestClient(t, hub.URL)
			err := test.do(c)
			if (err == nil) != test.ok {
				t.Errorf("err = %v", err)
			}
			if err != nil && err.(*Error).Kind() != KindConflict {
				t.Errorf("err = %v, want the conflict", err)
			}
			requests := hub.requests()
			if len(requests) != test.attempts {
				t.Errorf("made %d attempts, want %d", len(requests), test.attempts)
			}
			for _, r := range requests {
				if r.Header.Get("Idempotency-Key") != requests[0].Header.Get("Idempotency-Key") {
					t.Error("the idempotency key changed")
				}
			}
		})
	}
}

func TestDeleteDraftNotFound(t *testing.T) {
	gone := problem(404, "not_found")
	hub := serveAnswers(t, gone)
	c, _ := newTestClient(t, hub.URL)
	wantError(t, c.DeleteDraft(t.Context(), "obs-1"), "not_found")

	// The first delete got through although its answer did not.
	hub = serveAnswers(t, answer{status: 502}, gone)
	c, _ = newTestClient(t, hub.URL)
	if err := c.DeleteDraft(t.Context(), "obs-1"); err != nil {
		t.Errorf("on a retry: %v", err)
	}
}

func TestRetryAfter(t *testing.T) {
	date := func(d time.Duration) string { return time.Now().Add(d).UTC().Format(http.TimeFormat) }
	for _, test := range []struct {
		name, header string
		low, high    time.Duration
	}{
		{"seconds", "7", 7 * time.Second, 7 * time.Second},
		{"zero", "0", 0, 0},
		{"not capped", "3600", time.Hour, time.Hour},
		{"date", date(time.Hour), 59 * time.Minute, time.Hour},
		{"past date", date(-time.Hour), 0, 0},
		{"negative", "-5", backoffBase, backoffBase},
		{"garbage", "soon", backoffBase, backoffBase},
		{"not a number", "NaN", backoffBase, backoffBase},
		{"infinite", "Inf", backoffBase, backoffBase},
	} {
		t.Run(test.name, func(t *testing.T) {
			hub := serveAnswers(t,
				answer{status: 429, header: map[string]string{"Retry-After": test.header}},
				answer{status: 200, body: observationJSON(nil)})
			c, slept := newTestClient(t, hub.URL)
			if _, err := c.GetObservation(t.Context(), "obs-1"); err != nil {
				t.Fatal(err)
			}
			if len(*slept) != 1 || (*slept)[0] < test.low || (*slept)[0] > test.high {
				t.Errorf("slept %v, want %v to %v", *slept, test.low, test.high)
			}
		})
	}

	t.Run("on the final error", func(t *testing.T) {
		hub := serveAnswers(t, answer{status: 429, header: map[string]string{"Retry-After": "7"}})
		c, slept := newTestClient(t, hub.URL)
		_, err := c.GetObservation(t.Context(), "obs-1")
		if e := wantError(t, err, "rate_limited"); e.RetryAfter != 7*time.Second {
			t.Errorf("RetryAfter = %v", e.RetryAfter)
		}
		if want := seconds(7, 7, 7, 7); !slices.Equal(*slept, want) {
			t.Errorf("slept %v, want %v", *slept, want)
		}
	})
}

func TestNetworkFailureIsRetried(t *testing.T) {
	hub := serve(t, func(w http.ResponseWriter, r *http.Request, _ recorded) {
		if r.Header.Get("Cut-Off") != "" {
			w.Header().Set("Content-Length", "10000") // the connection ends early
		}
		io.WriteString(w, observationJSON(nil))
	})
	var keys []string
	c, slept := newTestClient(t, hub.URL, withTransport(func(r *http.Request) (*http.Response, error) {
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		switch len(keys) {
		case 1:
			return nil, errors.New("connection refused")
		case 2:
			r = r.Clone(r.Context())
			r.Header.Set("Cut-Off", "yes")
		}
		return http.DefaultTransport.RoundTrip(r)
	}))
	if _, err := c.FinalizeDraft(t.Context(), "obs-1", "the-key"); err != nil {
		t.Fatal(err)
	}
	if want := seconds(0.5, 1); !slices.Equal(*slept, want) {
		t.Errorf("slept %v, want %v", *slept, want)
	}
	if want := []string{"the-key", "the-key", "the-key"}; !slices.Equal(keys, want) {
		t.Errorf("idempotency keys = %v", keys)
	}
}

func TestLastingNetworkFailure(t *testing.T) {
	cause := errors.New("no route to host")
	attempts := 0
	c, _ := newTestClient(t, "https://api.example.org", withTransport(func(*http.Request) (*http.Response, error) {
		attempts++
		return nil, cause
	}))
	_, err := c.GetObservation(t.Context(), "obs-1")
	e := wantError(t, err, CodeTransportError)
	if attempts != 5 || e.Status != 0 || e.Kind() != KindTransport || !errors.Is(err, cause) {
		t.Errorf("attempts %d, status %d, kind %v, cause kept %v", attempts, e.Status, e.Kind(), errors.Is(err, cause))
	}
	if strings.Contains(fmt.Sprintf("%v %+v %#v", err, e, e), testSecret) {
		t.Error("the error shows the key")
	}
}

func TestCancellation(t *testing.T) {
	t.Run("during the wait", func(t *testing.T) {
		hub := serveAnswers(t, answer{status: 503})
		c, _ := newTestClient(t, hub.URL)
		ctx, cancel := context.WithCancel(t.Context())
		c.sleep = func(ctx context.Context, _ time.Duration) error {
			cancel()
			return sleep(ctx, time.Hour)
		}
		_, err := c.GetObservation(ctx, "obs-1")
		wantCanceled(t, err)
		if n := len(hub.requests()); n != 1 {
			t.Errorf("made %d attempts, want 1", n)
		}
	})

	t.Run("during the request", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		hub := serve(t, func(_ http.ResponseWriter, r *http.Request, _ recorded) {
			cancel()
			<-r.Context().Done()
		})
		c, slept := newTestClient(t, hub.URL)
		_, err := c.GetObservation(ctx, "obs-1")
		wantCanceled(t, err)
		if n := len(hub.requests()); n != 1 || len(*slept) != 0 {
			t.Errorf("made %d attempts and slept %v", n, *slept)
		}
	})

	t.Run("as a retryable answer arrives", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		attempts := 0
		c, _ := newTestClient(t, "https://api.example.org", withTransport(func(r *http.Request) (*http.Response, error) {
			attempts++
			cancel()
			return &http.Response{StatusCode: 503, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
		}))
		_, err := c.GetObservation(ctx, "obs-1")
		if attempts != 1 {
			t.Errorf("made %d attempts, want 1", attempts)
		}
		wantCanceled(t, err)
	})

	t.Run("deadline", func(t *testing.T) {
		hub := serveAnswers(t, answer{status: 200, body: observationJSON(nil)})
		c, _ := newTestClient(t, hub.URL)
		ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancel()
		_, err := c.GetObservation(ctx, "obs-1")
		if !errors.Is(err, context.DeadlineExceeded) || len(hub.requests()) != 0 {
			t.Errorf("err = %v after %d requests", err, len(hub.requests()))
		}
	})
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	other := serveAnswers(t, answer{status: 200, body: observationJSON(nil)})
	following := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return nil }}
	report := writeFile(t, "a.xlsx", "report")
	for _, status := range []int{301, 302, 303, 307, 308} {
		hub := serveAnswers(t, answer{status: status, header: map[string]string{"Location": other.URL + "/elsewhere"}})
		for name, options := range map[string][]Option{"default": nil, "custom": {WithHTTPClient(following)}} {
			c, _ := newTestClient(t, hub.URL, options...)
			if _, err := c.GetObservation(t.Context(), "obs-1"); err == nil {
				t.Errorf("%d with the %s HTTP client: a redirect was taken as success", status, name)
			}
			target := UploadTarget{Slot: SlotReport, Filename: "a.xlsx", UploadURL: hub.URL, FileKey: "k"}
			wantError(t, c.UploadToS3(t.Context(), target, report), CodeUploadFailed)
		}
		if n := len(hub.requests()); n != 4 {
			t.Errorf("%d: %d requests, want 4", status, n)
		}
	}
	if n := len(other.requests()); n != 0 {
		t.Errorf("%d requests reached the other host", n)
	}
	if following.CheckRedirect(nil, nil) != nil {
		t.Error("the caller's HTTP client was changed")
	}
}

func TestUnusableIDsAreNotSent(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client, err := New("key", WithBaseURL(server.URL))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, id := range []string{"", ".", ".."} {
		_, attachmentErr := client.DeleteAttachment(ctx, "obs-1", id)
		_, slotErr := client.DeleteFile(ctx, "obs-1", id)
		for _, err := range []error{client.DeleteDraft(ctx, id), attachmentErr, slotErr} {
			var e *Error
			if !errors.As(err, &e) || e.Code != CodeUsageError {
				t.Errorf("id %q: got %v, want %s", id, err, CodeUsageError)
			}
		}
	}
	if requests != 0 {
		t.Errorf("%d requests were sent", requests)
	}
}
