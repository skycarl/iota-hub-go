package iotahub

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Kind groups error codes by category.
type Kind int

const (
	// KindOther covers everything else, including 5xx answers and problems
	// found before a request, such as an unreadable file.
	KindOther Kind = iota
	// KindRateLimit is a 429.
	KindRateLimit
	// KindAuth means the key is missing, wrong, expired or not allowed to do this.
	KindAuth
	// KindNotFound is a 404. A resource that belongs to someone else reports
	// this too.
	KindNotFound
	// KindConflict is a 409: the resource is not in a state that allows the call.
	KindConflict
	// KindRequest is a 400 or 422: the API rejected the request itself.
	KindRequest
	// KindTransport means no response arrived.
	KindTransport
)

// Codes of the errors this package raises itself. All other codes come from
// the API.
const (
	CodeUploadFailed       = "upload_failed"
	CodeDownloadFailed     = "download_failed"
	CodeFileExists         = "file_exists"
	CodeNotADirectory      = "not_a_directory"
	CodeNotWritable        = "not_writable"
	CodeInvalidExtension   = "invalid_extension"
	CodeTransportError     = "transport_error"
	CodeTimeout            = "timeout"
	CodeAmbiguousFiles     = "ambiguous_files"
	CodeMissingFiles       = "missing_files"
	CodeBlockedAttachment  = "blocked_attachment"
	CodeAttachmentTooLarge = "attachment_too_large"
	CodeTooManyAttachments = "too_many_attachments"
	CodeMissingAPIKey      = "missing_api_key"
	CodeInvalidConfig      = "invalid_config"
	CodeInvalidResponse    = "invalid_response"
	CodeUsageError         = "usage_error"
	// CodeHTTPError is an unsuccessful answer that is not in the API's format,
	// such as one from a proxy. A 429 or 5xx like that gets the API's own
	// rate_limited or internal_error.
	CodeHTTPError = "http_error"
)

// Error is a problem reported by the API, or a failure to reach it.
type Error struct {
	// Code identifies the problem. It is stable; use it for program logic.
	Code string
	// Message explains the problem to a person. Its wording may change.
	Message string
	// Hint suggests a next step. It can be empty.
	Hint string
	// Details holds fields specific to the code. It is never nil.
	Details map[string]any
	// Status is the HTTP status, or 0 if no response arrived.
	Status int
	// RetryAfter is the wait the API asked for, or 0 if it gave none.
	RetryAfter time.Duration
	// Err is the underlying error, if there is one.
	Err error
}

func (e *Error) Error() string {
	text := e.Code + ": " + e.Message
	if e.Hint != "" {
		text += " (hint: " + e.Hint + ")"
	}
	return text
}

func (e *Error) Unwrap() error { return e.Err }

// ObservationID returns the observation the error is about, or "" if it names
// none. After a failed [Client.SubmitFiles] it is the draft left on the Hub.
func (e *Error) ObservationID() string {
	id, _ := e.Details["observation_id"].(string)
	return id
}

// Kind returns the category of the error.
func (e *Error) Kind() Kind {
	switch {
	case e.Code == CodeUploadFailed || e.Code == CodeDownloadFailed:
		// The status is the storage service's. Its 403 means an expired
		// link or a changed file, not a bad API key.
		return KindOther
	case e.Status == http.StatusTooManyRequests || e.Code == "rate_limited":
		return KindRateLimit
	case isAuthCode(e.Code) || e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden:
		return KindAuth
	case e.Code == "not_found" || e.Status == http.StatusNotFound:
		return KindNotFound
	case e.Status == http.StatusConflict:
		return KindConflict
	case e.Status == http.StatusBadRequest || e.Status == http.StatusUnprocessableEntity:
		return KindRequest
	case e.Code == CodeTransportError:
		return KindTransport
	}
	return KindOther
}

func isAuthCode(code string) bool {
	switch code {
	case CodeMissingAPIKey, "malformed_api_key", "unknown_api_key", "invalid_api_key",
		"expired_api_key", "inactive_user", "insufficient_scope", "forbidden":
		return true
	}
	return false
}

func newError(code, message, hint string, details map[string]any) *Error {
	if details == nil {
		details = map[string]any{}
	}
	return &Error{Code: code, Message: message, Hint: hint, Details: details}
}

// responseError turns an unsuccessful API answer into an Error. A gateway can
// answer with HTML or nothing at all, so the body may not be the API's.
func responseError(method, path string, status int, header http.Header, body []byte) *Error {
	var problem struct {
		Code    string         `json:"code"`
		Message string         `json:"message"`
		Hint    string         `json:"hint"`
		Details map[string]any `json:"details"`
	}
	var e *Error
	if json.Unmarshal(body, &problem) == nil && problem.Code != "" {
		if problem.Message == "" {
			problem.Message = problem.Code
		}
		e = newError(problem.Code, problem.Message, problem.Hint, problem.Details)
	} else {
		code := CodeHTTPError
		if status == http.StatusTooManyRequests {
			code = "rate_limited"
		} else if status >= 500 {
			code = "internal_error"
		}
		e = newError(code, "HTTP "+strconv.Itoa(status)+" from "+method+" "+path, "", nil)
	}
	e.Status = status
	e.RetryAfter, _ = parseRetryAfter(header.Get("Retry-After"))
	return e
}

// parseRetryAfter reads a Retry-After header, in seconds or as an HTTP date.
// ok is false when the header is absent or unusable.
func parseRetryAfter(value string) (wait time.Duration, ok bool) {
	value = strings.TrimSpace(value)
	if seconds, err := strconv.ParseFloat(value, 64); err == nil {
		if !(seconds >= 0 && seconds < math.MaxInt64/float64(time.Second)) {
			return 0, false
		}
		return time.Duration(seconds * float64(time.Second)), true
	}
	when, err := http.ParseTime(value)
	if err != nil {
		return 0, false
	}
	return max(0, time.Until(when)), true
}

const updateHint = "Update this program if a newer version exists."

func canceled(err error) *Error {
	e := newError(CodeTransportError, "The request was stopped: "+err.Error(), "", nil)
	e.Err = err
	return e
}

func unreadable(file File, err error) *Error {
	e := unreadableFile(file.Slot, file.Path, err)
	e.Details["filename"] = file.name()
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

// withoutPath drops the path the os package puts in its errors.
func withoutPath(err error) error {
	var pathError *fs.PathError
	if errors.As(err, &pathError) {
		return pathError.Err
	}
	var linkError *os.LinkError
	if errors.As(err, &linkError) {
		return linkError.Err
	}
	return err
}
