package iotahub

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	maxAttachments     = 25
	maxAttachmentBytes = 50 * 1024 * 1024

	pollFirst  = 2 * time.Second
	pollGrowth = 1.5
	pollCap    = 10 * time.Second
	// pollTimeout is how long WaitForChecks waits by default.
	pollTimeout = 10 * time.Minute
)

var blockedAttachmentExtensions = []string{
	".bat", ".cmd", ".dll", ".exe", ".jar", ".js", ".msi", ".php",
	".pl", ".ps1", ".py", ".rb", ".sh", ".so",
}

// File is a local file to upload.
type File struct {
	// Slot is one of the Slot constants. Only SlotAttachment can repeat.
	Slot string
	Path string
	// Name is the filename the Hub stores. Empty means the name in Path. Set
	// it to upload a file under another extension: the log slot, for example,
	// takes .txt files only.
	Name string
}

func (f File) name() string {
	if f.Name != "" {
		return f.Name
	}
	return filepath.Base(f.Path)
}

// Progress receives short messages to show while a call runs, such as
// "Uploading lightcurve (2/3)...". It can be nil.
type Progress func(message string)

func (p Progress) say(format string, args ...any) {
	if p != nil {
		p(fmt.Sprintf(format, args...))
	}
}

// UploadDraft creates a draft with the given files, uploads them and finalizes
// the draft, which starts its checks. It does not wait for the checks and
// never submits: send the observer to the WebURL of the result.
//
// If it fails after creating the draft, the draft stays, and the error's
// ObservationID names it. The observer can finish it in the web app,
// or [Client.DeleteDraft] can remove it.
func (c *Client) UploadDraft(ctx context.Context, files []File, progress Progress) (*Observation, error) {
	if err := checkFiles(files); err != nil {
		return nil, err
	}
	progress.say("Reading files...")
	declared := make([]DeclaredFile, len(files))
	for i, file := range files {
		size, digest, err := measure(ctx, file)
		if err != nil {
			return nil, err
		}
		declared[i] = DeclaredFile{Slot: file.Slot, Filename: file.name(), Size: size, SHA256: digest}
	}

	progress.say("Creating draft (%d files)...", len(files))
	created, err := c.CreateDraft(ctx, DraftCreateRequest{Files: declared}, NewIdempotencyKey())
	if err != nil {
		return nil, err
	}
	observation, err := c.fillDraft(ctx, created, files, progress)
	if err != nil {
		var e *Error
		if errors.As(err, &e) {
			if _, ok := e.Details["observation_id"]; !ok {
				e.Details["observation_id"] = created.Observation.ObservationID
			}
		}
		return nil, err
	}
	return observation, nil
}

func (c *Client) fillDraft(ctx context.Context, created *DraftCreated, files []File, progress Progress) (*Observation, error) {
	matches := len(created.Uploads) == len(files)
	for i := 0; matches && i < len(files); i++ {
		matches = created.Uploads[i].Slot == files[i].Slot
	}
	if !matches {
		return nil, newError(CodeInvalidResponse,
			"The API did not return one upload target per file.",
			updateHint,
			map[string]any{"call": "POST /observations/drafts"})
	}

	id := created.Observation.ObservationID
	for i, file := range files {
		label := file.Slot
		if file.Slot == SlotAttachment {
			label = "attachment " + file.name()
		}
		progress.say("Uploading %s (%d/%d)...", label, i+1, len(files))
		if err := c.uploadDeclared(ctx, id, created.Uploads[i], file, progress); err != nil {
			return nil, err
		}
	}
	progress.say("Finalizing draft...")
	return c.FinalizeDraft(ctx, id, NewIdempotencyKey())
}

// uploadDeclared uploads one file of a new draft. A target can expire, so a
// failed upload is repeated once with a fresh one. The fresh target has to be
// finalized on its own; the draft would otherwise keep waiting for the first.
func (c *Client) uploadDeclared(ctx context.Context, observationID string, target UploadTarget, file File, progress Progress) error {
	err := c.UploadToS3(ctx, target, file.Path)
	var e *Error
	if err == nil || ctx.Err() != nil || errors.As(err, &e) && e.Code == CodeMissingFiles {
		return err
	}
	progress.say("Uploading %s again...", file.name())
	if _, err := c.putFile(ctx, observationID, file); err != nil {
		return err
	}
	if file.Slot == SlotAttachment {
		_, err := c.DeleteAttachment(ctx, observationID, target.AttachmentID)
		// A retried delete finds nothing if the first one got through.
		if errors.As(err, &e) && e.Kind() == KindNotFound {
			return nil
		}
		return err
	}
	return nil
}

// ReplaceFile puts a new file in its slot of an existing observation. Doing
// so to a submitted observation amends it.
func (c *Client) ReplaceFile(ctx context.Context, observationID string, file File) (*Observation, error) {
	if file.Slot == SlotAttachment {
		return nil, newError(CodeUsageError, "An attachment is added, not replaced.", "Use AddAttachment.", nil)
	}
	if err := checkFiles([]File{file}); err != nil {
		return nil, err
	}
	return c.putFile(ctx, observationID, file)
}

// AddAttachment adds the file at path to an existing observation. Name is the
// filename the Hub stores; empty means the name in path.
func (c *Client) AddAttachment(ctx context.Context, observationID, path, name string) (*Observation, error) {
	file := File{Slot: SlotAttachment, Path: path, Name: name}
	if err := checkFiles([]File{file}); err != nil {
		return nil, err
	}
	return c.putFile(ctx, observationID, file)
}

// putFile uploads one file through its own init, upload and finalize calls.
func (c *Client) putFile(ctx context.Context, observationID string, file File) (*Observation, error) {
	_, digest, err := measure(ctx, file)
	if err != nil {
		return nil, err
	}
	request := InitUploadRequest{Filename: file.name(), SHA256: digest}

	if file.Slot == SlotAttachment {
		target, err := c.InitAttachmentUpload(ctx, observationID, request)
		if err != nil {
			return nil, err
		}
		if err := c.UploadToS3(ctx, *target, file.Path); err != nil {
			return nil, err
		}
		return c.FinalizeAttachmentUpload(ctx, observationID, FinalizeAttachmentRequest{
			AttachmentID: target.AttachmentID, FileKey: target.FileKey, Filename: file.name(),
		}, NewIdempotencyKey())
	}

	target, err := c.InitFileUpload(ctx, observationID, file.Slot, request)
	if err != nil {
		return nil, err
	}
	if err := c.UploadToS3(ctx, *target, file.Path); err != nil {
		return nil, err
	}
	return c.FinalizeFileUpload(ctx, observationID, file.Slot, FinalizeUploadRequest{
		FileKey: target.FileKey, Filename: file.name(),
	}, NewIdempotencyKey())
}

// WaitForChecks polls an observation until its checks are over and returns it.
// It also returns when there is nothing to wait for, such as a draft that
// lacks a required file. The timeout counts the time between polls; 0 means
// ten minutes.
func (c *Client) WaitForChecks(ctx context.Context, observationID string, timeout time.Duration, progress Progress) (*Observation, error) {
	if timeout <= 0 {
		timeout = pollTimeout
	}
	var waited time.Duration
	interval := pollFirst
	for {
		observation, err := c.GetObservation(ctx, observationID)
		if err != nil {
			return nil, err
		}
		if checksDone(observation) {
			return observation, nil
		}
		if waited >= timeout {
			var status any
			if observation.Checks != nil {
				status = observation.Checks.Status
			}
			return nil, newError(CodeTimeout,
				fmt.Sprintf("The checks were still running after %v.", timeout),
				"They continue on the Hub. Open the draft in the web app to see the result.",
				map[string]any{
					"observation_id": observationID,
					"timeout":        timeout.Seconds(),
					"checks_status":  status,
				})
		}
		delay := min(interval, timeout-waited)
		progress.say("Waiting for checks...")
		if err := c.sleep(ctx, delay); err != nil {
			return nil, canceled(err)
		}
		waited += delay
		interval = min(time.Duration(float64(interval)*pollGrowth), pollCap)
	}
}

func checksDone(o *Observation) bool {
	if o.SubmissionStatus == "submitted" {
		return true
	}
	if o.Checks == nil {
		return !slices.Contains(o.NextActions, "poll")
	}
	return o.Checks.Status != "running" && o.Checks.Status != "pending"
}

// checkFiles finds what is wrong with files before anything is sent.
func checkFiles(files []File) error {
	if len(files) == 0 {
		return newError(CodeMissingFiles, "No files were given.", "Give at least the report.",
			map[string]any{"missing": []string{SlotReport}})
	}
	bySlot := map[string][]string{}
	var blocked, tooLarge []string
	for _, file := range files {
		handle, err := os.Open(file.Path)
		if err != nil {
			return unreadable(file, err)
		}
		info, err := handle.Stat()
		handle.Close()
		if err != nil {
			return unreadable(file, err)
		}
		// Not IsRegular: files that OneDrive syncs can report as irregular.
		if info.Mode()&(os.ModeDir|os.ModeDevice|os.ModeNamedPipe|os.ModeSocket) != 0 {
			return unreadable(file, errors.New("it is not a file"))
		}
		bySlot[file.Slot] = append(bySlot[file.Slot], file.name())
		if file.Slot != SlotAttachment {
			continue
		}
		extension := strings.ToLower(filepath.Ext(strings.TrimRight(file.name(), ". ")))
		if slices.Contains(blockedAttachmentExtensions, extension) {
			blocked = append(blocked, file.name())
		}
		if info.Size() > maxAttachmentBytes {
			tooLarge = append(tooLarge, file.name())
		}
	}

	for slot, names := range bySlot {
		if slot != SlotAttachment && len(names) > 1 {
			return newError(CodeAmbiguousFiles,
				fmt.Sprintf("The %s slot takes one file, not %d: %s.", slot, len(names), strings.Join(names, ", ")),
				"Upload the others as attachments.",
				map[string]any{"slot": slot, "candidates": names})
		}
	}
	// The Hub replaces an attachment by one with the same name.
	attached := map[string]bool{}
	for _, name := range bySlot[SlotAttachment] {
		if attached[name] {
			return newError(CodeAmbiguousFiles,
				"Two attachments are both named "+name+".", "Give each attachment its own name.",
				map[string]any{"slot": SlotAttachment, "candidates": []string{name, name}})
		}
		attached[name] = true
	}
	if len(blocked) > 0 {
		return newError(CodeBlockedAttachment,
			"The Hub refuses these file types as attachments: "+strings.Join(blocked, ", ")+".",
			"Leave them out.",
			map[string]any{"files": blocked, "blocked_extensions": slices.Clone(blockedAttachmentExtensions)})
	}
	if len(tooLarge) > 0 {
		return newError(CodeAttachmentTooLarge,
			"An attachment can be at most 50 MB: "+strings.Join(tooLarge, ", ")+".",
			"Leave them out.",
			map[string]any{"files": tooLarge, "max_size_bytes": maxAttachmentBytes})
	}
	if names := bySlot[SlotAttachment]; len(names) > maxAttachments {
		return newError(CodeTooManyAttachments,
			fmt.Sprintf("%d attachments were given; an observation takes at most %d.", len(names), maxAttachments),
			"Leave some out.",
			map[string]any{"files": names, "count": len(names), "max_allowed": maxAttachments})
	}
	return nil
}

func unreadable(file File, err error) *Error {
	e := unreadableFile(file.Slot, file.Path, err)
	e.Details["filename"] = file.name()
	return e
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

// NewIdempotencyKey returns a random UUID for one logical call. Sending the
// same key again returns the first answer instead of repeating the write.
func NewIdempotencyKey() string {
	var b [16]byte
	rand.Read(b[:]) // never fails since Go 1.24
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
