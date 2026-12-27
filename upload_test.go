package iotahub

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// sizedFile makes a file of the given size without writing its content.
func sizedFile(t *testing.T, name string, size int64) string {
	t.Helper()
	path := writeFile(t, name, "")
	if err := os.Truncate(path, size); err != nil {
		t.Fatal(err)
	}
	return path
}

func digest(content string) string {
	sum := sha256.Sum256([]byte(content))
	return base64.StdEncoding.EncodeToString(sum[:])
}

type formPart struct{ name, filename, value string }

func parseForm(r recorded) ([]formPart, error) {
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return nil, err
	}
	reader := multipart.NewReader(bytes.NewReader(r.Body), params["boundary"])
	var parts []formPart
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			return parts, nil
		} else if err != nil {
			return nil, err
		}
		value, err := io.ReadAll(part)
		if err != nil {
			return nil, err
		}
		parts = append(parts, formPart{part.FormName(), part.FileName(), string(value)})
	}
}

// fakeHub behaves like the Hub's draft API and its storage. As the real one
// does, it refuses to finalize a draft while a declared file is pending.
type fakeHub struct {
	api, s3 *testServer
	// s3Fail says how the nth upload, from 1, fails: 0 for not at all, -1 for
	// a dropped connection, otherwise the status.
	s3Fail func(n int) int
	// created runs before a new draft is answered.
	created func()
	// deleteAnswers replace the answers to deletes, after the delete is done.
	deleteAnswers []answer

	mu       sync.Mutex
	targets  map[string]*fakeTarget // by file key
	issued   int
	declared []DeclaredFile
	uploads  int
}

type fakeTarget struct {
	slot, filename, sha256, attachmentID string
	stored                               *formPart
	pending                              bool // blocks the draft's finalize
	committed                            bool
}

func newFakeHub(t *testing.T) *fakeHub {
	h := &fakeHub{
		s3Fail:  func(int) int { return 0 },
		created: func() {},
		targets: map[string]*fakeTarget{},
	}
	h.s3 = serve(t, h.serveS3)
	h.api = serve(t, h.serveAPI)
	return h
}

func (h *fakeHub) uploadCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.uploads
}

func (h *fakeHub) issue(slot, filename, sha string, pending bool) UploadTarget {
	h.issued++
	key := fmt.Sprintf("key-%d", h.issued)
	target := &fakeTarget{slot: slot, filename: filename, sha256: sha, pending: pending}
	if slot == SlotAttachment {
		target.attachmentID = fmt.Sprintf("att-%d", h.issued)
	}
	h.targets[key] = target
	return UploadTarget{
		Slot: slot, Filename: filename, UploadURL: h.s3.URL + "/bucket", FileKey: key, AttachmentID: target.attachmentID,
		Fields: FormFields{{"x-amz-checksum-sha256", sha}, {"key", key}, {"Policy", "e30="}},
	}
}

func (h *fakeHub) serveS3(w http.ResponseWriter, _ *http.Request, r recorded) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.uploads++
	if status := h.s3Fail(h.uploads); status < 0 {
		panic(http.ErrAbortHandler)
	} else if status > 0 {
		w.WriteHeader(status)
		return
	}
	parts, err := parseForm(r)
	if err != nil || len(parts) == 0 {
		w.WriteHeader(400)
		return
	}
	file := parts[len(parts)-1]
	for _, part := range parts {
		if target := h.targets[part.value]; part.name == "key" && target != nil && target.sha256 == digest(file.value) {
			target.stored = &file
			w.WriteHeader(204)
			return
		}
	}
	w.WriteHeader(403)
}

func (h *fakeHub) serveAPI(w http.ResponseWriter, _ *http.Request, r recorded) {
	h.mu.Lock()
	defer h.mu.Unlock()
	reply := func(value any) { json.NewEncoder(w).Encode(value) }
	observation := json.RawMessage(observationJSON(map[string]any{"web_url": "https://hub.example.org/obs-1"}))
	var body struct {
		Filename     string `json:"filename"`
		SHA256       string `json:"sha256"`
		FileKey      string `json:"file_key"`
		AttachmentID string `json:"attachment_id"`
	}
	json.Unmarshal(r.Body, &body)

	path := strings.TrimPrefix(r.call(), r.Method+" /observations/")
	segments := strings.Split(path, "/")
	switch {
	case path == "drafts":
		h.created()
		var request DraftCreateRequest
		json.Unmarshal(r.Body, &request)
		h.declared = request.Files
		var uploads []UploadTarget
		for _, file := range request.Files {
			uploads = append(uploads, h.issue(file.Slot, file.Filename, file.SHA256, true))
		}
		w.WriteHeader(201)
		reply(map[string]any{"observation": observation, "uploads": uploads})
	case strings.HasSuffix(path, "/upload/init"):
		slot := SlotAttachment
		if segments[1] == "files" {
			slot = segments[2]
		}
		reply(h.issue(slot, body.Filename, body.SHA256, false))
	case strings.HasSuffix(path, "/upload/finalize"):
		target := h.targets[body.FileKey]
		if target == nil || target.stored == nil || target.filename != body.Filename || target.attachmentID != body.AttachmentID {
			problem(409, "upload_missing").write(w)
			return
		}
		target.committed = true
		for _, other := range h.targets {
			if target.slot != SlotAttachment && other.slot == target.slot {
				other.pending = false
			}
		}
		reply(observation)
	case r.Method == "DELETE" && len(segments) == 3 && segments[1] == "attachments":
		found := false
		for key, target := range h.targets {
			if target.attachmentID == segments[2] {
				delete(h.targets, key)
				found = true
			}
		}
		if len(h.deleteAnswers) > 0 {
			h.deleteAnswers[0].write(w)
			h.deleteAnswers = h.deleteAnswers[1:]
		} else if found {
			reply(observation)
		} else {
			problem(404, "not_found").write(w)
		}
	case path == "obs-1/finalize":
		for _, target := range h.targets {
			if target.pending && target.stored == nil {
				problem(409, "upload_missing").write(w)
				return
			}
		}
		for _, target := range h.targets {
			target.committed = target.committed || target.pending
		}
		reply(observation)
	default:
		problem(404, "not_found").write(w)
	}
}

// files lists what the draft ended up with, as "slot filename content".
func (h *fakeHub) files() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var files []string
	for _, target := range h.targets {
		if target.committed {
			files = append(files, fmt.Sprintf("%s %s %s", target.slot, target.stored.filename, target.stored.value))
		}
	}
	slices.Sort(files)
	return files
}

func TestUploadToS3Form(t *testing.T) {
	const content = "frame,signal\r\n1,2\x00\xff\n"
	for _, status := range []int{200, 201, 204} {
		s3 := serveAnswers(t, answer{status: status})
		c, _ := newTestClient(t, "https://api.example.org")
		target := UploadTarget{
			Slot: SlotLightcurve, Filename: "stored.csv", UploadURL: s3.URL, FileKey: "k",
			Fields: FormFields{{"zeta", "1"}, {"key", "uploads/ü"}, {"acl", ""}, {"Policy", "e30=="}},
		}
		if err := c.UploadToS3(t.Context(), target, writeFile(t, "local.csv", content)); err != nil {
			t.Fatalf("%d: %v", status, err)
		}
		r := s3.requests()[0]
		parts, err := parseForm(r)
		if err != nil {
			t.Fatal(err)
		}
		want := []formPart{
			{"zeta", "", "1"}, {"key", "", "uploads/ü"}, {"acl", "", ""}, {"Policy", "", "e30=="},
			{"file", "stored.csv", content},
		}
		if !slices.Equal(parts, want) {
			t.Errorf("form = %q, want %q", parts, want)
		}
		if r.Method != "POST" || r.ContentLength != int64(len(r.Body)) || len(r.TransferEncoding) != 0 {
			t.Errorf("%s with Content-Length %d and Transfer-Encoding %v for %d bytes",
				r.Method, r.ContentLength, r.TransferEncoding, len(r.Body))
		}
		if r.Header.Get("X-API-Key") != "" || r.Header.Get("Authorization") != "" || strings.Contains(fmt.Sprint(r.Header), testSecret) {
			t.Errorf("credentials were sent to storage: %v", r.Header)
		}
	}
}

func TestUploadToS3Failure(t *testing.T) {
	report := writeFile(t, "local.xlsx", "report")
	for _, test := range []struct {
		name, path string
		status     int
		code       string
	}{
		{"rejected", report, 403, CodeUploadFailed},
		{"storage down", report, 503, CodeUploadFailed},
		{"dropped connection", report, -1, CodeTransportError},
		{"no such file", filepath.Join(t.TempDir(), "gone.xlsx"), 204, CodeMissingFiles},
		{"unreadable", t.TempDir(), 204, CodeMissingFiles}, // a directory opens but cannot be read
	} {
		t.Run(test.name, func(t *testing.T) {
			s3 := serve(t, func(w http.ResponseWriter, _ *http.Request, _ recorded) {
				if test.status < 0 {
					panic(http.ErrAbortHandler)
				}
				w.WriteHeader(test.status)
			})
			c, slept := newTestClient(t, "https://api.example.org")
			target := UploadTarget{Slot: SlotReport, Filename: "stored.xlsx", UploadURL: s3.URL + "/?signature=private", FileKey: "k"}
			err := c.UploadToS3(t.Context(), target, test.path)
			e := wantError(t, err, test.code)
			if e.Details["slot"] != SlotReport || e.Details["filename"] != "stored.xlsx" {
				t.Errorf("Details = %v", e.Details)
			}
			if test.code == CodeMissingFiles && e.Details["path"] != test.path {
				t.Errorf("Details[path] = %v", e.Details["path"])
			}
			want := 0
			if test.code == CodeUploadFailed {
				want = test.status
			}
			if e.Status != want {
				t.Errorf("Status = %d, want %d", e.Status, want)
			}
			if len(s3.requests()) > 1 || len(*slept) != 0 {
				t.Error("the upload was retried")
			}
			if strings.Contains(err.Error(), "signature") {
				t.Errorf("the error shows the signed address: %v", err)
			}
		})
	}
}

// The server stops reading, so the file is stuck half sent.
func TestStalledUploadEnds(t *testing.T) {
	release := make(chan struct{})
	s3 := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer s3.Close()
	defer close(release)
	c, _ := newTestClient(t, "https://api.example.org")
	c.stallTimeout = 200 * time.Millisecond

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	target := UploadTarget{Slot: SlotApertureRecord, Filename: "a.pymovie", UploadURL: s3.URL, FileKey: "k"}
	err := c.UploadToS3(ctx, target, sizedFile(t, "a.pymovie", 64*1024*1024)) // more than sockets buffer
	e := wantError(t, err, CodeTransportError)
	if ctx.Err() != nil {
		t.Fatal("the upload did not end by itself")
	}
	if e.Status != 0 || e.Details["slot"] != SlotApertureRecord || e.Details["filename"] != "a.pymovie" {
		t.Errorf("error = %+v", e)
	}
}

// A slow upload that keeps moving may take longer than the stall timeout.
func TestSlowUploadIsNotStalled(t *testing.T) {
	c, _ := newTestClient(t, "https://api.example.org", withTransport(func(r *http.Request) (*http.Response, error) {
		for buffer := make([]byte, 1024); ; time.Sleep(25 * time.Millisecond) {
			if err := r.Context().Err(); err != nil {
				return nil, err
			}
			if _, err := r.Body.Read(buffer); err == io.EOF {
				return &http.Response{StatusCode: 204, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
			} else if err != nil {
				return nil, err
			}
		}
	}))
	c.stallTimeout = 400 * time.Millisecond
	target := UploadTarget{Slot: SlotReport, Filename: "a.xlsx", UploadURL: "https://s3.example.org", FileKey: "k"}
	if err := c.UploadToS3(t.Context(), target, sizedFile(t, "a.xlsx", 24*1024)); err != nil {
		t.Fatal(err)
	}
}

func TestUploadDraft(t *testing.T) {
	hub := newFakeHub(t)
	c, _ := newTestClient(t, hub.api.URL)
	files := []File{
		{Slot: SlotReport, Path: writeFile(t, "r.xlsx", "report")},
		{Slot: SlotLog, Path: writeFile(t, "pyote.log", "log lines"), Name: "pyote_log.txt"},
		{Slot: SlotAttachment, Path: writeFile(t, "plot.png", "plot 1")},
		{Slot: SlotAttachment, Path: writeFile(t, "plot.png", "plot 2"), Name: "plot2.png"},
	}
	var messages []string
	observation, err := uploadDraft(c, t.Context(), files, func(m string) { messages = append(messages, m) })
	if err != nil {
		t.Fatal(err)
	}
	if observation.ObservationID != "obs-1" || observation.WebURL == "" {
		t.Errorf("observation = %+v", observation)
	}
	if len(messages) < 2 || messages[0] != "Reading files..." {
		t.Errorf("progress = %q", messages)
	}

	// Nothing else is called; in particular, the draft is not submitted.
	if want := []string{"POST /observations/drafts", "POST /observations/obs-1/finalize"}; !slices.Equal(hub.api.calls(), want) {
		t.Errorf("calls = %v, want %v", hub.api.calls(), want)
	}
	wantDeclared := []DeclaredFile{
		{SlotReport, "r.xlsx", 6, digest("report")},
		{SlotLog, "pyote_log.txt", 9, digest("log lines")},
		{SlotAttachment, "plot.png", 6, digest("plot 1")},
		{SlotAttachment, "plot2.png", 6, digest("plot 2")},
	}
	if !slices.Equal(hub.declared, wantDeclared) {
		t.Errorf("declared = %+v, want %+v", hub.declared, wantDeclared)
	}
	wantFiles := []string{"attachment plot.png plot 1", "attachment plot2.png plot 2", "log pyote_log.txt log lines", "report r.xlsx report"}
	if !slices.Equal(hub.files(), wantFiles) {
		t.Errorf("files = %q, want %q", hub.files(), wantFiles)
	}

	requests := hub.api.requests()
	create, finalize := requests[0].Header.Get("Idempotency-Key"), requests[1].Header.Get("Idempotency-Key")
	if !uuid4.MatchString(create) || !uuid4.MatchString(finalize) || create == finalize {
		t.Errorf("idempotency keys = %q and %q, want two UUID4s", create, finalize)
	}
	if !strings.Contains(string(requests[0].Body), `"auto_submit_when_clean":false`) {
		t.Errorf("the draft could submit itself: %s", requests[0].Body)
	}
}

func TestUploadRecovery(t *testing.T) {
	const oldDeclaration = "DELETE /observations/obs-1/attachments/att-2"
	gone := problem(404, "not_found")
	for _, test := range []struct {
		name, slot    string
		failure       int
		deleteAnswers []answer
		deletes       int
	}{
		{"rejected", SlotLog, 403, nil, 0},
		{"storage down", SlotLog, 500, nil, 0},
		{"dropped connection", SlotLog, -1, nil, 0},
		{"attachment rejected", SlotAttachment, 403, nil, 1},
		{"attachment dropped", SlotAttachment, -1, nil, 1},
		{"attachment already gone", SlotAttachment, 403, []answer{gone}, 1},
		{"attachment delete repeated", SlotAttachment, 403, []answer{{status: 502}, gone}, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			hub := newFakeHub(t)
			hub.deleteAnswers = test.deleteAnswers
			hub.s3Fail = func(n int) int {
				if n == 2 {
					return test.failure
				}
				return 0
			}
			c, _ := newTestClient(t, hub.api.URL)
			_, err := uploadDraft(c, t.Context(), []File{
				{Slot: SlotReport, Path: writeFile(t, "r.xlsx", "report")},
				{Slot: test.slot, Path: writeFile(t, "pyote.log", "log lines"), Name: "pyote_log.txt"},
			}, nil)
			if err != nil {
				t.Fatalf("%v, after %v", err, hub.api.calls())
			}
			want := []string{test.slot + " pyote_log.txt log lines", "report r.xlsx report"}
			if !slices.Equal(hub.files(), want) {
				t.Errorf("files = %q, want %q", hub.files(), want)
			}
			if hub.uploadCount() != 3 {
				t.Errorf("%d uploads, want 3", hub.uploadCount())
			}
			deletes := 0
			keys := map[string]bool{}
			for _, r := range hub.api.requests() {
				if r.call() == oldDeclaration {
					deletes++
				}
				if key := r.Header.Get("Idempotency-Key"); key != "" {
					keys[key] = true
				}
			}
			if deletes != test.deletes {
				t.Errorf("the old declaration was deleted %d times, want %d", deletes, test.deletes)
			}
			if len(keys) != 3 {
				t.Errorf("%d idempotency keys, want one each for create and the two finalizes", len(keys))
			}
		})
	}
}

func TestSecondUploadFailureLeavesDraft(t *testing.T) {
	for _, slot := range []string{SlotReport, SlotAttachment} {
		t.Run(slot, func(t *testing.T) {
			hub := newFakeHub(t)
			hub.s3Fail = func(int) int { return 403 }
			c, _ := newTestClient(t, hub.api.URL)
			_, err := uploadDraft(c, t.Context(), []File{{Slot: slot, Path: writeFile(t, "a.xlsx", "x")}}, nil)
			e := wantError(t, err, CodeUploadFailed)
			if e.Status != 403 || e.Details["slot"] != slot || e.Details["observation_id"] != "obs-1" || e.ObservationID() != "obs-1" {
				t.Errorf("error = %+v", e)
			}
			if hub.uploadCount() != 2 {
				t.Errorf("%d uploads, want 2", hub.uploadCount())
			}
			for _, call := range hub.api.calls() {
				if call == "DELETE /observations/obs-1" || call == "POST /observations/obs-1/finalize" {
					t.Errorf("unexpected call %s", call)
				}
			}
		})
	}
}

func TestObservationIDInDetails(t *testing.T) {
	for _, test := range []struct{ name, details, want string }{
		{"added", `{"slot":"log"}`, "obs-1"},
		{"no details", `null`, "obs-1"},
		{"given by the API", `{"observation_id":"obs-9"}`, "obs-9"},
	} {
		t.Run(test.name, func(t *testing.T) {
			hub := newFakeHub(t)
			api := serve(t, func(w http.ResponseWriter, r *http.Request, request recorded) {
				if strings.HasSuffix(request.Path, "/finalize") {
					answer{status: 409, body: `{"code":"refused","message":"No.","details":` + test.details + `}`}.write(w)
					return
				}
				hub.serveAPI(w, r, request)
			})
			c, _ := newTestClient(t, api.URL)
			_, err := uploadDraft(c, t.Context(), []File{{Slot: SlotReport, Path: writeFile(t, "a.xlsx", "x")}}, nil)
			if e := wantError(t, err, "refused"); e.ObservationID() != test.want {
				t.Errorf("Details = %v, want observation_id %s", e.Details, test.want)
			}
		})
	}
}

func TestFileVanishes(t *testing.T) {
	check := func(t *testing.T, err error, path string) {
		t.Helper()
		e := wantError(t, err, CodeMissingFiles)
		for name, want := range map[string]any{
			"slot": SlotReport, "filename": "a.xlsx", "path": path, "observation_id": "obs-1",
		} {
			if e.Details[name] != want {
				t.Errorf("Details[%s] = %v, want %v", name, e.Details[name], want)
			}
		}
	}

	t.Run("between create and upload", func(t *testing.T) {
		hub := newFakeHub(t)
		path := writeFile(t, "a.xlsx", "x")
		hub.created = func() { os.Remove(path) }
		c, _ := newTestClient(t, hub.api.URL)
		_, err := uploadDraft(c, t.Context(), []File{{Slot: SlotReport, Path: path}}, nil)
		check(t, err, path)
		if want := []string{"POST /observations/drafts"}; hub.uploadCount() != 0 || !slices.Equal(hub.api.calls(), want) {
			t.Errorf("%d uploads and calls %v, want no retry", hub.uploadCount(), hub.api.calls())
		}
	})

	t.Run("before the second upload", func(t *testing.T) {
		hub := newFakeHub(t)
		hub.s3Fail = func(int) int { return 403 }
		path := writeFile(t, "a.xlsx", "x")
		c, _ := newTestClient(t, hub.api.URL)
		_, err := uploadDraft(c, t.Context(), []File{{Slot: SlotReport, Path: path}}, func(string) {
			if hub.uploadCount() == 1 { // the file is closed between uploads
				os.Remove(path)
			}
		})
		check(t, err, path)
	})
}

func TestCanceledUpload(t *testing.T) {
	t.Run("while reading the files", func(t *testing.T) {
		hub := newFakeHub(t)
		c, _ := newTestClient(t, hub.api.URL)
		ctx, cancel := context.WithCancel(t.Context())
		_, err := uploadDraft(c, ctx, []File{{Slot: SlotReport, Path: writeFile(t, "a.xlsx", "x")}}, func(string) { cancel() })
		wantCanceled(t, err)
		if calls := hub.api.calls(); len(calls) != 0 {
			t.Errorf("calls = %v, want none", calls)
		}
	})

	t.Run("while sending a file", func(t *testing.T) {
		hub := newFakeHub(t)
		ctx, cancel := context.WithCancel(t.Context())
		hub.s3Fail = func(int) int { cancel(); return -1 }
		c, _ := newTestClient(t, hub.api.URL)
		_, err := uploadDraft(c, ctx, []File{{Slot: SlotReport, Path: writeFile(t, "a.xlsx", "x")}}, nil)
		if e := wantCanceled(t, err); e.ObservationID() != "obs-1" {
			t.Errorf("Details = %v", e.Details)
		}
		if hub.uploadCount() != 1 || len(hub.api.calls()) != 1 {
			t.Errorf("%d uploads and calls %v, want no recovery", hub.uploadCount(), hub.api.calls())
		}
	})
}

func TestReplaceFileAndAddAttachment(t *testing.T) {
	hub := newFakeHub(t)
	c, _ := newTestClient(t, hub.api.URL)
	path := writeFile(t, "pyote.log", "log lines")
	if _, err := c.ReplaceFile(t.Context(), "obs-1", File{Slot: SlotLog, Path: path, Name: "log.txt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.AddAttachment(t.Context(), "obs-1", path, "notes.txt"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"attachment notes.txt log lines", "log log.txt log lines"}; !slices.Equal(hub.files(), want) {
		t.Errorf("files = %q, want %q", hub.files(), want)
	}
	want := []string{
		"POST /observations/obs-1/files/log/upload/init",
		"POST /observations/obs-1/files/log/upload/finalize",
		"POST /observations/obs-1/attachments/upload/init",
		"POST /observations/obs-1/attachments/upload/finalize",
	}
	if !slices.Equal(hub.api.calls(), want) {
		t.Errorf("calls = %v, want %v", hub.api.calls(), want)
	}
	_, err := c.ReplaceFile(t.Context(), "obs-1", File{Slot: SlotAttachment, Path: path})
	wantError(t, err, CodeUsageError)
}

func attachments(path string, names ...string) []File {
	var files []File
	for _, name := range names {
		files = append(files, File{Slot: SlotAttachment, Path: path, Name: name})
	}
	return files
}

func numbered(n int) []string {
	var names []string
	for i := range n {
		names = append(names, fmt.Sprintf("%d.txt", i))
	}
	return names
}

func TestFilesAreCheckedBeforeAnyRequest(t *testing.T) {
	small := writeFile(t, "small.txt", "x")
	script := writeFile(t, "script.py", "x")
	big := sizedFile(t, "big.bin", 50*1024*1024+1)
	gone := filepath.Join(t.TempDir(), "gone.xlsx")
	for _, test := range []struct {
		name    string
		files   []File
		code    string
		details map[string]any
	}{
		{"no files", nil, CodeMissingFiles, map[string]any{"missing": []string{SlotReport}}},
		{"missing report", []File{{Slot: SlotReport, Path: gone}}, CodeMissingFiles, map[string]any{"missing": []string{SlotReport}}},
		{"missing attachment", attachments(gone, ""), CodeMissingFiles, map[string]any{"missing": []string{SlotAttachment}}},
		{"folder", []File{{Slot: SlotLog, Path: t.TempDir()}}, CodeMissingFiles, map[string]any{"missing": []string{SlotLog}}},
		{"two reports", []File{{Slot: SlotReport, Path: small, Name: "a.xlsx"}, {Slot: SlotReport, Path: small, Name: "b.xlsx"}},
			CodeAmbiguousFiles, map[string]any{"slot": SlotReport, "candidates": []string{"a.xlsx", "b.xlsx"}}},
		{"same attachment name", append(attachments(small, ""), attachments(script, "a.txt", "small.txt")...),
			CodeAmbiguousFiles, map[string]any{"slot": SlotAttachment, "candidates": []string{"small.txt", "small.txt"}}},
		{"one blocked", attachments(small, "a.exe"), CodeBlockedAttachment, map[string]any{"files": []string{"a.exe"}}},
		{"several blocked", append(attachments(small, "a.exe", "ok.txt", "RUN.Sh", "lib.so. ."), attachments(script, "")...),
			CodeBlockedAttachment, map[string]any{"files": []string{"a.exe", "RUN.Sh", "lib.so. .", "script.py"}}},
		{"one too large", attachments(big, ""), CodeAttachmentTooLarge, map[string]any{"files": []string{"big.bin"}}},
		{"several too large", append(attachments(big, "a.bin", "b.bin"), attachments(small, "")...),
			CodeAttachmentTooLarge, map[string]any{"files": []string{"a.bin", "b.bin"}, "max_size_bytes": 52428800}},
		{"too many", attachments(small, numbered(26)...),
			CodeTooManyAttachments, map[string]any{"files": numbered(26), "count": 26, "max_allowed": 25}},
	} {
		t.Run(test.name, func(t *testing.T) {
			hub := newFakeHub(t)
			c, _ := newTestClient(t, hub.api.URL)
			check := func(call string, err error) {
				t.Helper()
				e := wantError(t, err, test.code)
				for name, want := range test.details {
					if fmt.Sprint(e.Details[name]) != fmt.Sprint(want) {
						t.Errorf("%s: Details[%s] = %v, want %v", call, name, e.Details[name], want)
					}
				}
			}
			_, err := uploadDraft(c, t.Context(), test.files, nil)
			check("UploadDraft", err)
			if len(test.files) == 1 {
				file := test.files[0]
				if file.Slot == SlotAttachment {
					_, err = c.AddAttachment(t.Context(), "obs-1", file.Path, file.Name)
					check("AddAttachment", err)
				} else {
					_, err = c.ReplaceFile(t.Context(), "obs-1", file)
					check("ReplaceFile", err)
				}
			}
			if calls := hub.api.calls(); len(calls) != 0 {
				t.Errorf("calls = %v, want none", calls)
			}
		})
	}
}

func TestBlockedExtensions(t *testing.T) {
	want := strings.Fields(".bat .cmd .dll .exe .jar .js .msi .php .pl .ps1 .py .rb .sh .so")
	path := writeFile(t, "a.txt", "x")
	c, _ := newTestClient(t, "https://api.example.org")
	for _, extension := range want {
		_, err := c.AddAttachment(t.Context(), "obs-1", path, "a"+extension)
		listed, _ := wantError(t, err, CodeBlockedAttachment).Details["blocked_extensions"].([]string)
		if !slices.Equal(slices.Sorted(slices.Values(listed)), want) {
			t.Fatalf("blocked_extensions = %v", listed)
		}
	}
}

// Files at the limits, and large files in a slot, go to the API.
func TestFilesWithinTheLimits(t *testing.T) {
	small := writeFile(t, "small.txt", "x")
	for name, files := range map[string][]File{
		"25 attachments":      attachments(small, numbered(25)...),
		"attachment of 50 MB": attachments(sizedFile(t, "a.bin", 50*1024*1024), ""),
		"large slot file":     {{Slot: SlotApertureRecord, Path: sizedFile(t, "a.pymovie", 50*1024*1024+1)}},
		"renamed script":      attachments(writeFile(t, "a.py", "x"), "a.txt"),
	} {
		t.Run(name, func(t *testing.T) {
			hub := serveAnswers(t, problem(422, "validation_error"))
			c, _ := newTestClient(t, hub.URL)
			_, err := uploadDraft(c, t.Context(), files, nil)
			wantError(t, err, "validation_error")
		})
	}
}

// checksJSON is a draft whose checks have the given status; "" means no checks.
func checksJSON(status string, fields map[string]any) string {
	observation := map[string]any{"next_actions": []string{"poll"}}
	if status != "" {
		observation["checks"] = map[string]any{"run_id": "run-1", "status": status}
	}
	maps.Copy(observation, fields)
	return observationJSON(observation)
}

func TestWaitForChecksStops(t *testing.T) {
	for _, test := range []struct {
		name, body string
		done       bool
	}{
		{"complete", checksJSON("complete", nil), true},
		{"error", checksJSON("error", nil), true},
		{"new status", checksJSON("added_later", nil), true},
		{"submitted", checksJSON("running", map[string]any{"submission_status": "submitted"}), true},
		{"nothing to wait for", checksJSON("", map[string]any{"next_actions": []string{"upload_files"}}), true},
		{"pending", checksJSON("pending", nil), false},
		{"running", checksJSON("running", nil), false},
		{"not started", checksJSON("", nil), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			hub := serveAnswers(t, answer{status: 200, body: test.body}, answer{status: 200, body: checksJSON("complete", nil)})
			c, slept := newTestClient(t, hub.URL)
			if _, err := c.WaitForChecks(t.Context(), "obs-1", 0, nil); err != nil {
				t.Fatal(err)
			}
			want := seconds(2)
			if test.done {
				want = nil
			}
			if !slices.Equal(*slept, want) || len(hub.requests()) != len(want)+1 {
				t.Errorf("slept %v over %d polls, want %v", *slept, len(hub.requests()), want)
			}
		})
	}
}

func TestWaitForChecksTimeout(t *testing.T) {
	t.Run("default", func(t *testing.T) {
		hub := serveAnswers(t, answer{status: 200, body: checksJSON("running", nil)})
		c, slept := newTestClient(t, hub.URL)
		_, err := c.WaitForChecks(t.Context(), "obs-1", 0, nil)
		wantError(t, err, CodeTimeout)
		if want := seconds(2, 3, 4.5, 6.75, 10, 10); len(*slept) < 6 || !slices.Equal((*slept)[:6], want) {
			t.Fatalf("slept %v, want it to start with %v", *slept, want)
		}
		var total time.Duration
		for _, d := range *slept {
			total += d
		}
		if total != 10*time.Minute || slices.Max(*slept) != 10*time.Second {
			t.Errorf("slept %v in total and at most %v", total, slices.Max(*slept))
		}
	})

	for _, status := range []string{"running", ""} {
		t.Run(fmt.Sprintf("short, checks %q", status), func(t *testing.T) {
			hub := serveAnswers(t, answer{status: 200, body: checksJSON(status, nil)})
			c, slept := newTestClient(t, hub.URL)
			_, err := c.WaitForChecks(t.Context(), "obs-1", 4*time.Second, nil)
			e := wantError(t, err, CodeTimeout)
			// The last delay is cut to the budget, and one more poll follows it.
			if want := seconds(2, 2); !slices.Equal(*slept, want) {
				t.Errorf("slept %v, want %v", *slept, want)
			}
			const get = "GET /observations/obs-1"
			if want := []string{get, get, get}; !slices.Equal(hub.calls(), want) {
				t.Errorf("calls = %v, want %v", hub.calls(), want)
			}
			var wantStatus any
			if status != "" {
				wantStatus = status
			}
			got, ok := e.Details["checks_status"]
			if !ok || got != wantStatus || e.Details["observation_id"] != "obs-1" || e.Details["timeout"] != 4.0 {
				t.Errorf("Details = %v", e.Details)
			}
		})
	}
}

func TestWaitForChecksErrors(t *testing.T) {
	t.Run("canceled", func(t *testing.T) {
		hub := serveAnswers(t, answer{status: 200, body: checksJSON("running", nil)})
		c, _ := newTestClient(t, hub.URL)
		ctx, cancel := context.WithCancel(t.Context())
		c.sleep = func(ctx context.Context, _ time.Duration) error {
			cancel()
			return sleep(ctx, time.Hour)
		}
		_, err := c.WaitForChecks(ctx, "obs-1", 0, nil)
		wantCanceled(t, err)
		if n := len(hub.requests()); n != 1 {
			t.Errorf("%d polls, want 1", n)
		}
	})

	t.Run("API error", func(t *testing.T) {
		hub := serveAnswers(t, answer{status: 200, body: checksJSON("running", nil)}, problem(404, "not_found"))
		c, _ := newTestClient(t, hub.URL)
		_, err := c.WaitForChecks(t.Context(), "obs-1", 0, nil)
		wantError(t, err, "not_found")
	})
}

// failingAfter is a context that is canceled after its Err was read n times.
type failingAfter struct {
	context.Context
	left int
}

func (c *failingAfter) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

func TestMeasureStopsWhenCanceled(t *testing.T) {
	path := sizedFile(t, "a.pymovie", 50*1024*1024)
	ctx := &failingAfter{t.Context(), 3}
	_, _, err := measure(ctx, File{Slot: SlotApertureRecord, Path: path})
	wantCanceled(t, err)
	if ctx.left < -5 {
		t.Errorf("reading went on for %d more reads", -ctx.left)
	}
}

func TestNewIdempotencyKey(t *testing.T) {
	a, b := NewIdempotencyKey(), NewIdempotencyKey()
	if !uuid4.MatchString(a) || !uuid4.MatchString(b) || a == b {
		t.Errorf("keys = %q and %q, want two UUID4s", a, b)
	}
}

// uploadDraft runs the upload half of SubmitFiles.
func uploadDraft(c *Client, ctx context.Context, files []File, progress Progress) (*Observation, error) {
	result, err := c.SubmitFiles(ctx, files, SubmitOptions{NoWait: true, Progress: progress})
	if err != nil {
		return nil, err
	}
	return result.Observation, nil
}
