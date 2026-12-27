package iotahub

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	apiPrefix = "/public/v1"

	// maxRetries is how often a failed API request is sent again.
	maxRetries  = 4
	backoffBase = 500 * time.Millisecond
	backoffCap  = 20 * time.Second

	// requestTimeout bounds one attempt of an API request.
	requestTimeout = 30 * time.Second
)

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

// send makes a call and returns its decoded answer. Methods cannot have type
// parameters, so it takes the client.
func send[T any](ctx context.Context, c *Client, call apiCall) (*T, error) {
	out := new(T)
	call.out = out
	if err := c.do(ctx, call); err != nil {
		return nil, err
	}
	return out, nil
}

func apiPath(segments ...string) string {
	var path strings.Builder
	for _, segment := range segments {
		path.WriteString("/" + url.PathEscape(segment))
	}
	return path.String()
}

func keyOrNew(idempotencyKey string) string {
	if idempotencyKey == "" {
		return NewIdempotencyKey()
	}
	return idempotencyKey
}

// NewIdempotencyKey returns a random UUID for one logical call. Sending the
// same key again returns the first answer instead of repeating the write.
func NewIdempotencyKey() string {
	var b [16]byte
	rand.Read(b[:]) // never fails since Go 1.24
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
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

func (s *ConnectStarted) missing() []string {
	return empty("request_id", s.RequestID, "collect_code", s.CollectCode,
		"verification_url", s.VerificationURL, "user_code", s.UserCode)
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
