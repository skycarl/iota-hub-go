package iotahub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultBaseURL is the production API.
const DefaultBaseURL = "https://api.iota-hub.com"

const (
	apiPrefix        = "/public/v1"
	defaultUserAgent = "iota-hub-go/" + Version

	// maxRetries is how often a failed API request is sent again.
	maxRetries  = 4
	backoffBase = 500 * time.Millisecond
	backoffCap  = 20 * time.Second

	// requestTimeout bounds one attempt of an API request.
	requestTimeout = 30 * time.Second
	// uploadStallTimeout ends an upload or download that stops making progress. There is
	// no limit on the whole transfer: an aperture record can be 500 MB.
	uploadStallTimeout = 60 * time.Second
	// uploadFinishTimeout replaces it once the whole file has been read: the
	// last megabytes can still sit in network buffers, out of sight.
	uploadFinishTimeout = 5 * time.Minute
)

const updateHint = "Update this program if a newer version exists."

// Client calls the IOTA Hub public API with one API key. It is safe for
// concurrent use.
type Client struct {
	apiKey       string
	baseURL      string
	userAgent    string
	http         *http.Client
	sleep        func(context.Context, time.Duration) error
	stallTimeout time.Duration
}

// Option changes how [New] sets up a Client.
type Option func(*Client)

// WithBaseURL uses another IOTA Hub deployment. The URL must be https, except
// for one on the local machine.
func WithBaseURL(baseURL string) Option {
	return func(c *Client) { c.baseURL = baseURL }
}

// WithUserAgent identifies your application, for example "GoPyOTE/1.4.0".
func WithUserAgent(userAgent string) Option {
	return func(c *Client) { c.userAgent = userAgent }
}

// WithHTTPClient sends requests through a copy of httpClient, for example one
// that uses a proxy. Its Timeout applies to uploads and downloads too, so leave it unset or
// long. Redirects are never followed.
func WithHTTPClient(httpClient *http.Client) Option {
	return func(c *Client) {
		if httpClient != nil {
			c.http = httpClient
		}
	}
}

// New returns a client for the given API key. Observers create keys in the
// web app.
func New(apiKey string, options ...Option) (*Client, error) {
	key, err := cleanKey(apiKey, "api_key", "Copy the key again from the API keys page, as one line.")
	if err != nil {
		return nil, err
	}
	c, err := NewWithoutKey(options...)
	if err != nil {
		return nil, err
	}
	c.apiKey = key
	return c, nil
}

// NewWithoutKey returns a client for the KeyExchange calls, which run before
// there is an API key. Every other call needs [New].
func NewWithoutKey(options ...Option) (*Client, error) {
	c := &Client{
		baseURL:      DefaultBaseURL,
		userAgent:    defaultUserAgent,
		http:         http.DefaultClient,
		sleep:        sleep,
		stallTimeout: uploadStallTimeout,
	}
	for _, option := range options {
		option(c)
	}

	// Go forwards custom headers such as X-API-Key when it follows a
	// redirect, even to another host.
	httpClient := *c.http
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	c.http = &httpClient

	var err error
	if c.baseURL, err = cleanBaseURL(c.baseURL); err != nil {
		return nil, err
	}
	if c.userAgent = strings.TrimSpace(c.userAgent); c.userAgent == "" {
		c.userAgent = defaultUserAgent
	}
	for _, r := range c.userAgent {
		if r < ' ' || r > '~' {
			return nil, newError(CodeInvalidConfig,
				"The user agent contains a control character or a non-ASCII character, so it cannot be sent.",
				"Use a plain name and version.", map[string]any{"field": "user_agent"})
		}
	}
	return c, nil
}

// String describes the client without its API key.
func (c Client) String() string { return "iotahub.Client(" + c.baseURL + ")" }

// GoString describes the client without its API key.
func (c Client) GoString() string { return c.String() }

func missingKey() *Error {
	return newError(CodeMissingAPIKey, "No IOTA Hub API key was given.",
		"Create a key on the API keys page of IOTA Hub.", nil)
}

// cleanKey returns a key that can be sent as a header, or an error that does
// not quote it.
func cleanKey(value, field, hint string) (string, error) {
	key := strings.TrimSpace(value)
	if key == "" {
		if field == "api_key" {
			return "", missingKey()
		}
		return "", newError(CodeInvalidConfig, "No OccultWatcher API key was given.", hint,
			map[string]any{"field": field})
	}
	for _, r := range key {
		if r < '!' || r > '~' {
			return "", newError(CodeInvalidConfig,
				"The API key contains a space, a control character or a non-ASCII character, so it cannot be sent.",
				hint, map[string]any{"field": field})
		}
	}
	return key, nil
}

func cleanBaseURL(baseURL string) (string, error) {
	base := strings.TrimRight(baseURL, "/")
	// The developer page shows the address with the prefix.
	base = strings.TrimRight(strings.TrimSuffix(base, apiPrefix), "/")

	parsed, err := url.Parse(base)
	if err == nil && parsed.Hostname() != "" {
		switch parsed.Scheme {
		case "https":
			return base, nil
		case "http":
			switch parsed.Hostname() {
			case "localhost", "127.0.0.1", "::1":
				return base, nil
			}
		}
	}
	return "", newError(CodeInvalidConfig,
		fmt.Sprintf("Refusing to send the API key to %q: the base URL must be https (plain http is allowed only for localhost).", baseURL),
		"Use the https:// address of the API.",
		map[string]any{"field": "base_url", "base_url": baseURL})
}

// apiCall is one request to the API.
type apiCall struct {
	method, path   string
	query          url.Values
	idempotencyKey string
	// withoutKey leaves out the Hub key. owAPIKey is sent if it is set.
	withoutKey bool
	owAPIKey   string
	in, out    any
}

// do sends a call, retrying 429, 5xx and network failures, and decodes the
// answer into out unless out is nil.
func (c *Client) do(ctx context.Context, call apiCall) error {
	method, path, idempotencyKey, in, out := call.method, call.path, call.idempotencyKey, call.in, call.out
	if c.apiKey == "" && !call.withoutKey {
		return missingKey()
	}
	// Escaping leaves these as they are, and a proxy that tidies the path would
	// send the request to another resource.
	for _, segment := range strings.Split(path[1:], "/") {
		if segment == "" || segment == "." || segment == ".." {
			return newError(CodeUsageError, "An id or slot in the request is empty or invalid.",
				"Pass the id as the API returned it.", nil)
		}
	}

	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return newError(CodeUsageError, "The request cannot be written as JSON: "+err.Error(), "", nil)
		}
	}

	for attempt := 0; ; attempt++ {
		status, header, answer, err := c.attempt(ctx, call, body)
		wait := min(backoffBase<<attempt, backoffCap)

		var failure *Error
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return canceled(ctx.Err())
			}
			failure = newError(CodeTransportError,
				fmt.Sprintf("%s %s failed: %v", method, path, err),
				"Check the connection, then try again.", nil)
			failure.Err = err
		case status >= 200 && status < 300:
			return decode(method, path, status, answer, out)
		default:
			failure = responseError(method, path, status, header, answer)
			// A delete whose first answer was lost finds nothing to delete.
			if method == http.MethodDelete && out == nil && attempt > 0 && status == http.StatusNotFound {
				return nil
			}
			// A lost first answer can mean that call is still running on the
			// server. Asking again with the same key returns its result.
			running := failure.Code == "concurrent_operation" && idempotencyKey != "" && attempt > 0
			if status != http.StatusTooManyRequests && status < 500 && !running {
				return failure
			}
			if asked, ok := parseRetryAfter(header.Get("Retry-After")); ok {
				wait = asked
			}
		}

		if ctx.Err() != nil {
			return canceled(ctx.Err())
		}
		if attempt >= maxRetries {
			return failure
		}
		if err := c.sleep(ctx, wait); err != nil {
			return canceled(err)
		}
	}
}

func (c *Client) attempt(ctx context.Context, call apiCall, body []byte) (int, http.Header, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	address := c.baseURL + apiPrefix + call.path
	if len(call.query) > 0 {
		address += "?" + call.query.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, call.method, address, reader)
	if err != nil {
		return 0, nil, nil, err
	}
	if !call.withoutKey {
		request.Header.Set("X-API-Key", c.apiKey)
	}
	if call.owAPIKey != "" {
		request.Header.Set("OW-ApiKey", call.owAPIKey)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", c.userAgent)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if call.idempotencyKey != "" {
		request.Header.Set("Idempotency-Key", call.idempotencyKey)
	}

	response, err := c.http.Do(request)
	if err != nil {
		return 0, nil, nil, withoutURL(err)
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		return 0, nil, nil, err
	}
	return response.StatusCode, response.Header, answer, nil
}

// UploadToS3 sends the file at path to an upload target. It does not send the
// API key: the target's form fields are the credential. A failed upload is not
// retried here, because the target may have expired.
func (c *Client) UploadToS3(ctx context.Context, target UploadTarget, path string) error {
	details := func() map[string]any {
		return map[string]any{"slot": target.Slot, "filename": target.Filename}
	}
	unreadable := func(err error) error {
		e := unreadableFile(target.Slot, path, err)
		e.Details["filename"] = target.Filename
		return e
	}

	file, err := os.Open(path)
	if err != nil {
		return unreadable(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return unreadable(err)
	}

	// Storage needs the length up front, so the form is written around the
	// file instead of being streamed with an unknown length.
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	for _, field := range target.Fields {
		if err := writer.WriteField(field.Name, field.Value); err != nil {
			return newError(CodeUploadFailed, err.Error(), "", details())
		}
	}
	if _, err := writer.CreateFormFile("file", target.Filename); err != nil {
		return newError(CodeUploadFailed, err.Error(), "", details())
	}
	head := form.Len()
	if err := writer.Close(); err != nil {
		return newError(CodeUploadFailed, err.Error(), "", details())
	}

	parent := ctx
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stalled := errors.New("it stopped making progress")
	timer := time.AfterFunc(c.stallTimeout, func() { cancel(stalled) })
	defer timer.Stop()

	content := &fileReader{file: file, onRead: func(err error) {
		if err != nil {
			timer.Reset(max(c.stallTimeout, uploadFinishTimeout))
		} else {
			timer.Reset(c.stallTimeout)
		}
	}}
	body := io.MultiReader(bytes.NewReader(form.Bytes()[:head]), content, bytes.NewReader(form.Bytes()[head:]))
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target.UploadURL, body)
	if err != nil {
		return newError(CodeInvalidResponse, "The API returned an upload address that is not a URL.", updateHint, details())
	}
	request.ContentLength = int64(form.Len()) + info.Size()
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("User-Agent", c.userAgent)

	response, err := c.http.Do(request)
	if err != nil {
		if readErr := content.failure(); readErr != nil {
			return unreadable(readErr)
		}
		if parent.Err() != nil {
			return canceled(parent.Err())
		}
		if cause := context.Cause(ctx); cause != nil {
			err = cause
		}
		err = withoutURL(err)
		e := newError(CodeTransportError,
			fmt.Sprintf("The upload of %s failed: %v", target.Filename, err),
			"Check the connection, then upload the file again.", details())
		e.Err = err
		return e
	}
	defer response.Body.Close()
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return nil
	}
	if parent.Err() != nil {
		return canceled(parent.Err())
	}
	e := newError(CodeUploadFailed,
		fmt.Sprintf("Storage rejected the upload of %s with HTTP %d.", target.Filename, response.StatusCode),
		"Upload the file again.", details())
	e.Status = response.StatusCode
	return e
}

func decode(method, path string, status int, answer []byte, out any) error {
	if out == nil {
		return nil
	}
	var fields []string
	err := json.Unmarshal(answer, out)
	if err == nil {
		if checked, ok := out.(interface{ missing() []string }); ok {
			fields = checked.missing()
		}
		if len(fields) == 0 {
			return nil
		}
		err = errors.New("missing " + strings.Join(fields, ", "))
	}
	var typeError *json.UnmarshalTypeError
	if errors.As(err, &typeError) && typeError.Field != "" {
		fields = []string{typeError.Field}
	}
	details := map[string]any{"call": method + " " + path}
	if len(fields) > 0 {
		details["fields"] = fields[:min(len(fields), 10)]
	}
	e := newError(CodeInvalidResponse,
		fmt.Sprintf("The answer to %s %s is not what the API describes.", method, path),
		"Check the base URL. "+updateHint, details)
	e.Status = status
	e.Err = err
	return e
}

// The missing methods name the required fields an answer lacks. They cover
// the fields this package or its callers cannot do without.

func (o *Observation) missing() []string {
	return empty("observation_id", o.ObservationID, "submission_status", o.SubmissionStatus,
		"created_at", o.CreatedAt, "updated_at", o.UpdatedAt)
}

func (d *DraftCreated) missing() []string {
	fields := d.Observation.missing()
	for i := range d.Uploads {
		fields = append(fields, d.Uploads[i].missing()...)
	}
	return fields
}

func (t *UploadTarget) missing() []string {
	return empty("slot", t.Slot, "filename", t.Filename, "upload_url", t.UploadURL, "file_key", t.FileKey)
}

func (e *Event) missing() []string {
	return empty("event_id", e.EventID, "status", e.Status)
}

func (l *FileList) missing() []string { return empty("observation_id", l.ObservationID) }

func (l *EventFileList) missing() []string { return empty("event_id", l.EventID) }

func (c *Checks) missing() []string {
	return empty("run_id", c.RunID, "status", c.Status)
}

func (r *CheckResponse) missing() []string { return empty("found", r.Found) }

func (r *KeyExchangeResult) missing() []string {
	return empty("api_key", r.APIKey, "key_id", r.KeyID)
}

func (s *SignInStarted) missing() []string {
	return empty("request_id", s.RequestID, "collect_code", s.CollectCode, "verification_url", s.VerificationURL)
}

// empty takes names and values in turn and returns the names without a value.
func empty(pairs ...string) []string {
	var names []string
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] == "" {
			names = append(names, pairs[i])
		}
	}
	return names
}

func canceled(err error) *Error {
	e := newError(CodeTransportError, "The request was stopped: "+err.Error(), "", nil)
	e.Err = err
	return e
}

func unreadableFile(slot, path string, err error) *Error {
	e := newError(CodeMissingFiles,
		fmt.Sprintf("Cannot read the %s file %s: %v.", slot, filepath.Base(path), withoutPath(err)),
		"Check that the file still exists and can be opened.",
		map[string]any{"missing": []string{slot}, "slot": slot, "path": path})
	e.Err = err
	return e
}

// withoutURL drops the address net/http puts in its errors.
func withoutURL(err error) error {
	var urlError *url.Error
	if errors.As(err, &urlError) {
		return urlError.Err
	}
	return err
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
