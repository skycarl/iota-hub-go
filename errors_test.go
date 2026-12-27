package iotahub

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestAPIError(t *testing.T) {
	hub := serveAnswers(t, answer{status: 409, body: `{"code":"already_submitted","message":"It was submitted.",
		"hint":"Open it.","details":{"observation_id":"obs-1","amendment_count":2}}`})
	c, _ := newTestClient(t, hub.URL)
	err := c.DeleteDraft(t.Context(), "obs-1")
	e := wantError(t, err, "already_submitted")
	if e.Message != "It was submitted." || e.Hint != "Open it." || e.Status != 409 || e.Kind() != KindConflict {
		t.Errorf("error = %+v", e)
	}
	if want := map[string]any{"observation_id": "obs-1", "amendment_count": 2.0}; !reflect.DeepEqual(e.Details, want) {
		t.Errorf("Details = %v, want %v", e.Details, want)
	}
	if e.ObservationID() != "obs-1" {
		t.Errorf("ObservationID() = %q", e.ObservationID())
	}
	if want := "already_submitted: It was submitted. (hint: Open it.)"; err.Error() != want {
		t.Errorf("Error() = %q, want %q", err.Error(), want)
	}
	e.Hint = ""
	if want := "already_submitted: It was submitted."; err.Error() != want {
		t.Errorf("Error() without a hint = %q, want %q", err.Error(), want)
	}
	for _, details := range []map[string]any{nil, {"observation_id": 5}} {
		if id := (&Error{Details: details}).ObservationID(); id != "" {
			t.Errorf("ObservationID() = %q for details %v", id, details)
		}
	}
}

func TestErrorBodyOutsideTheFormat(t *testing.T) {
	const html = "<html>Bad gateway</html>"
	for _, test := range []struct {
		status     int
		body, code string
	}{
		{429, "slow down", "rate_limited"},
		{500, "", "internal_error"},
		{502, html, "internal_error"},
		{503, `{"message":"Service Unavailable"}`, "internal_error"},
		{403, html, "http_error"},
		{404, "", "http_error"},
		{413, html, "http_error"},
		{422, `{"detail":[{"msg":"field required"}]}`, "http_error"},
		{400, `["code"]`, "http_error"},
		{400, `{"code":5}`, "http_error"},
		{400, `null`, "http_error"},
	} {
		t.Run(fmt.Sprintf("%d %s", test.status, test.body), func(t *testing.T) {
			hub := serveAnswers(t, answer{status: test.status, body: test.body})
			c, _ := newTestClient(t, hub.URL)
			_, err := c.GetObservation(t.Context(), "obs-1")
			e := wantError(t, err, test.code)
			if e.Status != test.status || len(e.Details) != 0 || e.Message == "" {
				t.Errorf("error = %+v", e)
			}
		})
	}
}

func TestKind(t *testing.T) {
	for _, test := range []struct {
		code   string
		status int
		want   Kind
	}{
		{"anything", 429, KindRateLimit},
		{"rate_limited", 0, KindRateLimit},
		{"forbidden", 429, KindRateLimit},
		{CodeMissingAPIKey, 0, KindAuth},
		{"malformed_api_key", 0, KindAuth},
		{"unknown_api_key", 0, KindAuth},
		{"invalid_api_key", 0, KindAuth},
		{"expired_api_key", 0, KindAuth},
		{"inactive_user", 0, KindAuth},
		{"insufficient_scope", 0, KindAuth},
		{"forbidden", 404, KindAuth},
		{"anything", 401, KindAuth},
		{"anything", 403, KindAuth},
		{"not_found", 409, KindNotFound},
		{"anything", 404, KindNotFound},
		{"open_findings", 409, KindConflict},
		{"anything", 400, KindRequest},
		{"validation_error", 422, KindRequest},
		{CodeTransportError, 0, KindTransport},
		{"internal_error", 500, KindOther},
		{CodeTimeout, 0, KindOther},
		{CodeInvalidResponse, 200, KindOther},
		// The status is the storage's, so it says nothing about the API key.
		{CodeUploadFailed, 400, KindOther},
		{CodeUploadFailed, 403, KindOther},
		{CodeUploadFailed, 404, KindOther},
		{CodeUploadFailed, 429, KindOther},
		{CodeUploadFailed, 503, KindOther},
	} {
		e := newError(test.code, "", "", nil)
		e.Status = test.status
		if got := e.Kind(); got != test.want {
			t.Errorf("%s with status %d is kind %d, want %d", test.code, test.status, got, test.want)
		}
	}
}

func TestInvalidResponse(t *testing.T) {
	get := func(c *Client) error { _, err := c.GetObservation(context.Background(), "obs-1"); return err }
	create := func(c *Client) error {
		_, err := c.CreateDraft(context.Background(), DraftCreateRequest{}, "")
		return err
	}
	const getCall, createCall = "/observations/obs-1", "/observations/drafts"
	for _, test := range []struct {
		name, body, method, path string
		do                       func(*Client) error
	}{
		{"HTML", "<html>Sign in</html>", "GET", getCall, get},
		{"empty", "", "GET", getCall, get},
		{"cut off", `{"observation_id":"obs-1"`, "GET", getCall, get},
		{"array", "[]", "GET", getCall, get},
		{"null", "null", "GET", getCall, get},
		{"no fields", "{}", "GET", getCall, get},
		{"wrong type", observationJSON(map[string]any{"version": "one"}), "GET", getCall, get},
		{"required fields missing", `{"observation_id":"obs-1"}`, "GET", getCall, get},
		{"no observation", `{"uploads":[]}`, "POST", createCall, create},
		{"incomplete target", `{"observation":` + observationJSON(nil) + `,"uploads":[{"slot":"report","filename":"a","file_key":"k"}]}`,
			"POST", createCall, create},
	} {
		t.Run(test.name, func(t *testing.T) {
			hub := serveAnswers(t, answer{status: 200, body: test.body})
			c, _ := newTestClient(t, hub.URL)
			e := wantError(t, test.do(c), CodeInvalidResponse)
			if e.Status != 200 {
				t.Errorf("Status = %d, want 200", e.Status)
			}
			call := fmt.Sprint(e.Details["call"])
			if !strings.HasPrefix(call, test.method+" ") || !strings.HasSuffix(call, test.path) {
				t.Errorf("Details[call] = %q, want %s and %s", call, test.method, test.path)
			}
			if n := len(hub.requests()); n != 1 {
				t.Errorf("%d requests, want no retry", n)
			}
		})
	}
}

// Conventions, section 10: details.fields names the fields that do not match,
// without their values.
func TestInvalidResponseNamesFields(t *testing.T) {
	hub := serveAnswers(t, answer{status: 200, body: observationJSON(map[string]any{"version": "private value"})})
	c, _ := newTestClient(t, hub.URL)
	_, err := c.GetObservation(t.Context(), "obs-1")
	e := wantError(t, err, CodeInvalidResponse)
	if fields := fmt.Sprint(e.Details["fields"]); !strings.Contains(fields, "version") {
		t.Errorf("Details[fields] = %s, want it to name version", fields)
	}
	if text := fmt.Sprint(err, e.Details); strings.Contains(text, "private value") {
		t.Errorf("the error shows a value: %s", text)
	}
}

// Conventions, section 10: client errors must include a useful hint. An error
// caused by the caller's own cancellation needs none.
func TestClientErrorsHaveHints(t *testing.T) {
	hub := serveAnswers(t, answer{status: 200, body: "{}"})
	c, _ := newTestClient(t, hub.URL)
	running := serveAnswers(t, answer{status: 200, body: checksJSON("running", nil)})
	waiting, _ := newTestClient(t, running.URL)
	report := writeFile(t, "a.xlsx", "report")
	upload := func(files ...File) error { _, err := uploadDraft(c, t.Context(), files, nil); return err }

	_, noKey := New("")
	_, badKey := New("a b")
	_, badURL := New(testKey, WithBaseURL("http://example.org"))
	_, badAgent := New(testKey, WithUserAgent("a\nb"))
	_, badAnswer := c.GetObservation(t.Context(), "obs-1")
	_, timeout := waiting.WaitForChecks(t.Context(), "obs-1", time.Second, nil)
	for name, err := range map[string]error{
		"no key":             noKey,
		"bad key":            badKey,
		"bad base URL":       badURL,
		"bad user agent":     badAgent,
		"invalid response":   badAnswer,
		"timeout":            timeout,
		"no files":           upload(),
		"missing file":       upload(File{Slot: SlotReport, Path: filepath.Join(t.TempDir(), "gone.xlsx")}),
		"two reports":        upload(File{Slot: SlotReport, Path: report}, File{Slot: SlotReport, Path: report}),
		"blocked attachment": upload(File{Slot: SlotAttachment, Path: report, Name: "a.exe"}),
		"bad upload address": c.UploadToS3(t.Context(), UploadTarget{UploadURL: "http://bad host/"}, report),
	} {
		if e, ok := err.(*Error); !ok {
			t.Errorf("%s: error is %T: %v", name, err, err)
		} else if e.Hint == "" {
			t.Errorf("%s: no hint in: %v", name, err)
		}
	}
}
