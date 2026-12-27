package iotahub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// newSubmitHub is a fakeHub that also answers polls, in order, repeating the
// last, and the submit call.
func newSubmitHub(t *testing.T, submit answer, polls ...answer) *fakeHub {
	h := newFakeHub(t)
	var mu sync.Mutex
	h.api = serve(t, func(w http.ResponseWriter, r *http.Request, request recorded) {
		switch request.call() {
		case "GET /observations/obs-1":
			mu.Lock()
			poll := polls[0]
			if len(polls) > 1 {
				polls = polls[1:]
			}
			mu.Unlock()
			poll.write(w)
		case "POST /observations/obs-1/submit":
			submit.write(w)
		default:
			h.serveAPI(w, r, request)
		}
	})
	return h
}

// draftAnswer is a polled draft with the given readiness and finished checks.
func draftAnswer(state string, fields map[string]any) answer {
	all := map[string]any{"version": 7, "readiness": map[string]any{"state": state}}
	for name, value := range fields {
		all[name] = value
	}
	return answer{status: 200, body: checksJSON("complete", all)}
}

func submittedAnswer() answer {
	return answer{status: 200, body: observationJSON(map[string]any{"submission_status": "submitted", "version": 8, "checks": nil, "readiness": nil})}
}

func TestSubmitFilesOutcomes(t *testing.T) {
	const get, submitCall = "GET /observations/obs-1", "POST /observations/obs-1/submit"
	running := answer{status: 200, body: checksJSON("running", map[string]any{"version": 5})}
	for _, test := range []struct {
		name    string
		options SubmitOptions
		polls   []answer
		outcome Outcome
		version int // of the returned observation
		calls   []string
	}{
		{"submitted", SubmitOptions{}, []answer{running, draftAnswer("ready", nil)}, OutcomeSubmitted, 8, []string{get, get, submitCall}},
		{"ready", SubmitOptions{NoSubmit: true}, []answer{draftAnswer("ready", nil)}, OutcomeReady, 7, []string{get}},
		{"findings", SubmitOptions{}, []answer{draftAnswer("needs_attention", nil)}, OutcomeNeedsAttention, 7, []string{get}},
		{"findings without submitting", SubmitOptions{NoSubmit: true}, []answer{draftAnswer("needs_attention", nil)}, OutcomeNeedsAttention, 7, []string{get}},
		{"no readiness", SubmitOptions{}, []answer{draftAnswer("", map[string]any{"readiness": nil})}, OutcomeNeedsAttention, 7, []string{get}},
		{"unknown state", SubmitOptions{}, []answer{draftAnswer("added_later", nil)}, OutcomeNeedsAttention, 7, []string{get}},
		{"missing file, so no checks", SubmitOptions{},
			[]answer{draftAnswer("needs_attention", map[string]any{"checks": nil, "next_actions": []string{"upload:log"}})}, OutcomeNeedsAttention, 7, []string{get}},
		// Readiness decides, not the number of findings.
		{"ready with a finding", SubmitOptions{}, []answer{draftAnswer("ready", map[string]any{"checks": map[string]any{
			"run_id": "r", "status": "complete", "findings": []any{map[string]any{"code": "x", "fingerprint": "f"}},
		}})}, OutcomeSubmitted, 8, []string{get, submitCall}},
		{"no wait", SubmitOptions{NoWait: true}, []answer{draftAnswer("ready", nil)}, OutcomeDraft, 1, nil},
		{"the Hub submitted it", SubmitOptions{AutoSubmitWhenClean: true}, []answer{running, submittedAnswer()}, OutcomeSubmitted, 8, []string{get, get}},
		{"the Hub submitted it despite NoSubmit", SubmitOptions{AutoSubmitWhenClean: true, NoSubmit: true}, []answer{submittedAnswer()}, OutcomeSubmitted, 8, []string{get}},
		// The Hub submits between the poll and the call, which then answers 200.
		{"the Hub submits first", SubmitOptions{AutoSubmitWhenClean: true}, []answer{draftAnswer("ready", nil)}, OutcomeSubmitted, 8, []string{get, submitCall}},
	} {
		t.Run(test.name, func(t *testing.T) {
			hub := newSubmitHub(t, submittedAnswer(), test.polls...)
			c, _ := newTestClient(t, hub.api.URL)
			got, err := c.SubmitFiles(t.Context(), []File{
				{Slot: SlotReport, Path: writeFile(t, "r.xlsx", "report")},
				{Slot: SlotLog, Path: writeFile(t, "a.log", "log"), Name: "a_log.txt"},
				{Slot: SlotAttachment, Path: writeFile(t, "plot.png", "plot")},
			}, test.options)
			if err != nil {
				t.Fatal(err)
			}
			if got.Outcome != test.outcome || got.Observation.ObservationID != "obs-1" || got.Observation.Version != test.version {
				t.Errorf("outcome %s with version %d, want %s with %d", got.Outcome, got.Observation.Version, test.outcome, test.version)
			}
			if want := map[string]string{SlotReport: "r.xlsx", SlotLog: "a_log.txt"}; !reflect.DeepEqual(got.Uploads, want) {
				t.Errorf("Uploads = %v", got.Uploads)
			}
			if !slices.Equal(got.Attachments, []string{"plot.png"}) || got.Ignored != nil || got.Symlinks != nil {
				t.Errorf("result = %+v", got)
			}
			want := append([]string{"POST /observations/drafts", "POST /observations/obs-1/finalize"}, test.calls...)
			if !slices.Equal(hub.api.calls(), want) {
				t.Errorf("calls = %v, want %v", hub.api.calls(), want)
			}

			keys := map[string]bool{}
			for _, r := range hub.api.requests() {
				if key := r.Header.Get("Idempotency-Key"); r.Method == "POST" && (!uuid4.MatchString(key) || keys[key]) {
					t.Errorf("%s has the idempotency key %q", r.call(), key)
				} else if r.Method == "POST" {
					keys[key] = true
				}
				if r.call() == submitCall && string(r.Body) != `{"version":7}` {
					t.Errorf("submitted %s, want the version of the last poll", r.Body)
				}
			}
			var created DraftCreateRequest
			if err := json.Unmarshal(hub.api.requests()[0].Body, &created); err != nil || created.AutoSubmitWhenClean != test.options.AutoSubmitWhenClean {
				t.Errorf("auto submit = %v, %v", created.AutoSubmitWhenClean, err)
			}
		})
	}
}

// What the checks said is kept from the draft; a submitted observation has
// no checks.
func TestSubmitFilesReportsTheChecks(t *testing.T) {
	hub := newSubmitHub(t, submittedAnswer(), draftAnswer("ready", map[string]any{
		"checks": map[string]any{
			"run_id": "r", "status": "complete", "open_findings": 0,
			"findings": []any{map[string]any{"code": "file_name_consistency", "fingerprint": "f"}},
			"skipped":  []any{map[string]any{"check_number": 12, "code": "c", "name": "Near predicted time", "status": "skipped", "reason": "100% unknown"}},
		},
		"owc": map[string]any{"resolution": map[string]any{"status": "ambiguous", "candidates": []any{map[string]any{"owc_event_id": "1-2-3-4-U5"}}}},
	}))
	c, _ := newTestClient(t, hub.api.URL)
	var messages []string
	got, err := c.SubmitFiles(t.Context(), []File{{Slot: SlotReport, Path: writeFile(t, "r.xlsx", "report")}},
		SubmitOptions{Progress: func(m string) { messages = append(messages, m) }})
	if err != nil {
		t.Fatal(err)
	}
	if got.Outcome != OutcomeSubmitted || got.Observation.Checks != nil {
		t.Errorf("result = %+v", got)
	}
	if len(got.SkippedChecks) != 1 || len(got.AdvisoryFindings) != 1 || !got.OWCUnresolved {
		t.Errorf("skipped %v, advisory %v, unresolved %v", got.SkippedChecks, got.AdvisoryFindings, got.OWCUnresolved)
	}
	text := strings.Join(messages, "\n")
	for _, want := range []string{"Uploading report (1/1)...", "WARNING", "[12] Near predicted time: 100% unknown", "ambiguous", "1-2-3-4-U5"} {
		if !strings.Contains(text, want) {
			t.Errorf("progress lacks %q:\n%s", want, text)
		}
	}
}

func TestSubmitFilesLateErrors(t *testing.T) {
	ready, running := draftAnswer("ready", nil), answer{status: 200, body: checksJSON("running", nil)}
	named := answer{status: 409, body: `{"code":"open_findings","message":"No.","details":{"observation_id":"from-api","open_findings":1}}`}
	for _, test := range []struct {
		name         string
		submit, poll answer
		storage      int // status of every upload
		options      SubmitOptions
		code, id     string
	}{
		{"upload", answer{}, ready, 403, SubmitOptions{}, CodeUploadFailed, "obs-1"},
		{"poll", answer{}, problem(404, "not_found"), 0, SubmitOptions{}, "not_found", "obs-1"},
		{"timeout", answer{}, running, 0, SubmitOptions{Timeout: 3 * time.Second}, CodeTimeout, "obs-1"},
		{"submit", problem(409, "stale_version"), ready, 0, SubmitOptions{}, "stale_version", "obs-1"},
		{"id given by the API", named, ready, 0, SubmitOptions{}, "open_findings", "from-api"},
	} {
		t.Run(test.name, func(t *testing.T) {
			hub := newSubmitHub(t, test.submit, test.poll)
			hub.s3Fail = func(int) int { return test.storage }
			c, slept := newTestClient(t, hub.api.URL)
			got, err := c.SubmitFiles(t.Context(), []File{{Slot: SlotReport, Path: writeFile(t, "r.xlsx", "report")}}, test.options)
			e := wantError(t, err, test.code)
			if got != nil || e.ObservationID() != test.id {
				t.Errorf("result %v, ObservationID %q, want %q", got, e.ObservationID(), test.id)
			}
			if test.code == CodeTimeout && !slices.Equal(*slept, seconds(2, 1)) {
				t.Errorf("slept %v", *slept)
			}
			for _, call := range hub.api.calls() {
				if strings.HasPrefix(call, "DELETE") {
					t.Error("the draft was deleted")
				}
			}
		})
	}

	t.Run("canceled", func(t *testing.T) {
		hub := newSubmitHub(t, answer{}, running)
		c, _ := newTestClient(t, hub.api.URL)
		ctx, cancel := context.WithCancel(t.Context())
		c.sleep = func(ctx context.Context, _ time.Duration) error { cancel(); return ctx.Err() }
		_, err := c.SubmitFiles(ctx, []File{{Slot: SlotReport, Path: writeFile(t, "r.xlsx", "report")}}, SubmitOptions{})
		if e := wantCanceled(t, err); e.ObservationID() != "obs-1" {
			t.Errorf("ObservationID = %q", e.ObservationID())
		}
	})

	t.Run("before the draft", func(t *testing.T) {
		hub := serveAnswers(t, problem(422, "validation_error"))
		c, _ := newTestClient(t, hub.URL)
		_, err := c.SubmitFiles(t.Context(), []File{{Slot: SlotReport, Path: writeFile(t, "r.xlsx", "report")}}, SubmitOptions{})
		if e := wantError(t, err, "validation_error"); e.ObservationID() != "" {
			t.Errorf("ObservationID = %q, but there is no draft", e.ObservationID())
		}
	})
}

func TestSubmitFolder(t *testing.T) {
	hub := newSubmitHub(t, submittedAnswer(), draftAnswer("ready", nil))
	c, _ := newTestClient(t, hub.api.URL)
	directory := makeFolder(t, "a.xlsx", "b.csv", "c.csv", "d_log.txt", "z.png", "Y.png")
	symlink(t, filepath.Join(directory, "z.png"), filepath.Join(directory, "link.png"))
	got, err := c.SubmitFolder(t.Context(), directory, FolderOptions{Lightcurve: filepath.Join(directory, "b.csv")}, SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{SlotReport: "a.xlsx", SlotLightcurve: "b.csv", SlotLog: "d_log.txt"}; !reflect.DeepEqual(got.Uploads, want) {
		t.Errorf("Uploads = %v", got.Uploads)
	}
	if got.Outcome != OutcomeSubmitted || !slices.Equal(got.Attachments, []string{"Y.png", "z.png"}) ||
		!slices.Equal(got.Ignored, []string{"c.csv"}) || !slices.Equal(got.Symlinks, []string{"link.png"}) {
		t.Errorf("result = %+v", got)
	}
	want := []string{"attachment Y.png Y.png", "attachment z.png z.png", "lightcurve b.csv b.csv", "log d_log.txt d_log.txt", "report a.xlsx a.xlsx"}
	if !slices.Equal(hub.files(), want) {
		t.Errorf("files = %q, want %q", hub.files(), want)
	}

	before := len(hub.api.requests())
	_, err = c.SubmitFolder(t.Context(), t.TempDir(), FolderOptions{}, SubmitOptions{})
	wantError(t, err, CodeMissingFiles)
	if len(hub.api.requests()) != before {
		t.Error("a folder without a report caused a request")
	}
}

func TestAdvisoryFindings(t *testing.T) {
	name, other := Finding{Code: "file_name_consistency", Fingerprint: "n"}, Finding{Code: "near_predicted_time", Fingerprint: "o"}
	dismissed := name
	dismissed.Dismissal = &Dismissal{}
	for _, test := range []struct {
		name     string
		open     int
		findings []Finding
		want     int
	}{
		{"none", 0, nil, 0},
		{"not counted", 0, []Finding{name, name}, 2},
		{"counted, as on a web draft", 1, []Finding{name}, 0},
		{"beside an open finding", 1, []Finding{other, name}, 1},
		{"all counted", 2, []Finding{other, name}, 0},
		{"unexplained difference", 0, []Finding{other, name}, 0},
		{"partly counted", 1, []Finding{name, name}, 0},
		{"dismissed", 0, []Finding{dismissed}, 0},
		{"one dismissed", 0, []Finding{dismissed, name}, 1},
		{"unknown code not counted", 0, []Finding{other}, 0},
	} {
		got := AdvisoryFindings(&Checks{OpenFindings: test.open, Findings: test.findings})
		if len(got) != test.want || slices.ContainsFunc(got, func(f Finding) bool { return f.Code != name.Code || f.Dismissal != nil }) {
			t.Errorf("%s: got %v, want %d", test.name, got, test.want)
		}
	}
	if AdvisoryFindings(nil) != nil || SkippedChecks(&Observation{}) != nil {
		t.Error("no checks gave findings or skipped checks")
	}
}

func TestOWCUnresolved(t *testing.T) {
	failed := &OWCResolution{Status: "not_found", Reason: "No event."}
	for _, test := range []struct {
		name, status string
		owc          *OWC
		want         bool
	}{
		{"unresolved", "draft", &OWC{Resolution: failed}, true},
		{"unknown choice", "draft", &OWC{Resolution: failed, Choice: "added_later"}, true},
		{"not looked for yet", "draft", &OWC{}, false},
		{"no owc", "draft", nil, false},
		{"submitted", "submitted", &OWC{Resolution: failed}, false},
		{"matched", "draft", &OWC{Resolution: failed, Choice: "matched"}, false},
		{"picked", "draft", &OWC{Resolution: failed, Choice: "picked"}, false},
		{"pasted", "draft", &OWC{Resolution: failed, Choice: "pasted"}, false},
		{"no link wanted", "draft", &OWC{Resolution: failed, Choice: "proceed_unlinked"}, false},
	} {
		o := &Observation{SubmissionStatus: test.status, OWC: test.owc}
		if got := OWCUnresolved(o); got != test.want || (len(CheckWarnings(o)) > 0) != test.want {
			t.Errorf("%s: %v with warnings %q, want %v", test.name, got, CheckWarnings(o), test.want)
		}
	}
}

// makeFolder makes a folder of files that hold their own names.
func makeFolder(t *testing.T, names ...string) string {
	t.Helper()
	directory := t.TempDir()
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return directory
}

// symlink skips the test where links cannot be made, as on most Windows
// machines.
func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if errors.Is(err, os.ErrExist) {
			t.Fatal(err)
		}
		t.Skip("cannot make symbolic links: ", err)
	}
}

func mustJSON(value any) []byte {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return data
}

// A link the JSON report named is a link: no warning.
func TestOWCLinkFromReport(t *testing.T) {
	o := &Observation{SubmissionStatus: "draft", OWC: &OWC{Choice: "report", Resolution: &OWCResolution{Status: "matched"}}}
	if OWCUnresolved(o) || len(CheckWarnings(o)) != 0 {
		t.Errorf("warnings = %v", CheckWarnings(o))
	}
}
