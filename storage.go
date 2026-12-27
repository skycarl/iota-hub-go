package iotahub

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"sync"
	"time"
)

const (
	// uploadStallTimeout ends an upload or download that stops making
	// progress. There is no limit on the whole transfer: an aperture record can
	// be 500 MB.
	uploadStallTimeout = 60 * time.Second
	// uploadFinishTimeout replaces it once the whole file has been read: the
	// last megabytes can still sit in network buffers, out of sight.
	uploadFinishTimeout = 5 * time.Minute
)

// UploadTarget is where to send one file. Pass it to [Client.UploadToS3].
type UploadTarget struct {
	Slot      string     `json:"slot"`
	Filename  string     `json:"filename"`
	UploadURL string     `json:"upload_url"`
	Fields    FormFields `json:"fields"`
	FileKey   string     `json:"file_key"`
	// AttachmentID is set only for attachments.
	AttachmentID string `json:"attachment_id"`
}

// FormField is one field of an upload form.
type FormField struct{ Name, Value string }

// FormFields are the fields of an upload form, in the order the API returned
// them. They are sent in that order, which a map would lose.
type FormFields []FormField

// UnmarshalJSON reads a JSON object of strings, keeping its order.
func (f *FormFields) UnmarshalJSON(data []byte) error {
	*f = nil
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if token, err := dec.Token(); err != nil {
		return err
	} else if token != json.Delim('{') {
		return fmt.Errorf("fields is not a JSON object")
	}
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return err
		}
		var value string
		if err := dec.Decode(&value); err != nil {
			return err
		}
		*f = append(*f, FormField{Name: name.(string), Value: value})
	}
	return nil
}

// MarshalJSON writes the fields as a JSON object, in order.
func (f FormFields) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	for i, field := range f {
		if i > 0 {
			out.WriteByte(',')
		}
		name, err := json.Marshal(field.Name)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(field.Value)
		if err != nil {
			return nil, err
		}
		out.Write(name)
		out.WriteByte(':')
		out.Write(value)
	}
	out.WriteByte('}')
	return out.Bytes(), nil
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

// SHA256Base64 returns the SHA-256 of a file as the API wants it, for
// [Client.CreateDraft] and the Init calls.
func SHA256Base64(path string) (string, error) {
	_, digest, err := measure(context.Background(), File{Path: path})
	return digest, err
}

// measure returns the size of a file and the base64 of its SHA-256.
func measure(ctx context.Context, file File) (int64, string, error) {
	handle, err := os.Open(file.Path)
	if err != nil {
		return 0, "", unreadable(file, err)
	}
	defer handle.Close()
	digest := sha256.New()
	size, err := io.Copy(digest, contextReader{ctx, handle})
	if ctx.Err() != nil {
		return 0, "", canceled(ctx.Err())
	}
	if err != nil {
		return 0, "", unreadable(file, err)
	}
	return size, base64.StdEncoding.EncodeToString(digest.Sum(nil)), nil
}

// contextReader stops reading once its context is done.
type contextReader struct {
	ctx  context.Context
	file io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.file.Read(p)
}

// fileReader reports each read of a file and remembers why one failed, so a
// local problem is not mistaken for a network one.
type fileReader struct {
	file   io.Reader
	onRead func(error)
	mu     sync.Mutex
	err    error
}

func (r *fileReader) Read(p []byte) (int, error) {
	n, err := r.file.Read(p)
	r.onRead(err)
	if err != nil && err != io.EOF {
		r.mu.Lock()
		r.err = err
		r.mu.Unlock()
	}
	return n, err
}

func (r *fileReader) failure() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}
