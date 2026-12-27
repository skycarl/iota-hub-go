package iotahub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// Source says whose files [Client.DownloadFiles] fetches.
type Source string

const (
	SourceObservation Source = "observation"
	SourceEvent       Source = "event"
)

// DownloadOptions changes what [Client.DownloadFiles] does.
type DownloadOptions struct {
	// Slot fetches the files of one slot only. Events have slots of their own,
	// such as "damit".
	Slot string
	// Overwrite replaces files that exist.
	Overwrite bool
	// Progress can be nil.
	Progress Progress
}

type download struct{ slot, filename, url, path string }

// DownloadFiles saves the files of an observation or event in a directory,
// which it creates if needed, and returns their paths. It checks every name
// first, and a file gets its name only once it is complete. Files finished
// before an error stay.
func (c *Client) DownloadFiles(ctx context.Context, source Source, id, directory string, options DownloadOptions) ([]string, error) {
	var files []download
	switch source {
	case SourceObservation:
		listing, err := c.ListObservationFiles(ctx, id)
		if err != nil {
			return nil, err
		}
		for _, link := range listing.Files {
			files = append(files, download{slot: link.Slot, filename: link.Filename, url: link.URL})
		}
	case SourceEvent:
		listing, err := c.ListEventFiles(ctx, id)
		if err != nil {
			return nil, err
		}
		for _, link := range listing.Files {
			files = append(files, download{slot: link.Slot, filename: link.Filename, url: link.URL})
		}
	default:
		return nil, newError(CodeUsageError, fmt.Sprintf("%q is not a source of files.", source),
			"Use SourceObservation or SourceEvent.", nil)
	}
	if options.Slot != "" {
		var wanted []download
		for _, file := range files {
			if file.slot == options.Slot {
				wanted = append(wanted, file)
			}
		}
		files = wanted
	}

	if directory == "" {
		directory = "."
	}
	if info, err := os.Stat(directory); err == nil && !info.IsDir() || errors.Is(err, syscall.ENOTDIR) {
		return nil, notADirectory(directory)
	}
	if len(files) == 0 {
		return nil, nil
	}
	if err := planDownloads(files, directory, options.Overwrite); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(directory, 0o777); err != nil {
		if errors.Is(err, syscall.ENOTDIR) {
			return nil, notADirectory(directory)
		}
		return nil, notWritable(directory, err)
	}

	var written []string
	for _, file := range files {
		options.Progress.say("Downloading %s...", filepath.Base(file.path))
		if err := c.fetch(ctx, file, options.Overwrite); err != nil {
			return written, err
		}
		written = append(written, file.path)
	}
	return written, nil
}

// planDownloads gives every file its path and refuses what cannot be written,
// before anything is.
func planDownloads(files []download, directory string, overwrite bool) error {
	seen := map[string]download{}
	for i := range files {
		file := &files[i]
		name, ok := safeName(file.filename)
		if !ok {
			return newError(CodeDownloadFailed,
				fmt.Sprintf("The API named a file this client will not write: %q.", file.filename),
				"Download it from the web app.",
				map[string]any{"filename": file.filename, "slot": file.slot})
		}
		file.path = filepath.Join(directory, name)

		// Windows and macOS ignore case in file names.
		folded := strings.ToLower(name)
		if first, ok := seen[folded]; ok {
			return newError(CodeDownloadFailed,
				fmt.Sprintf("Two files would both be written to %s: %q (%s) and %q (%s).",
					file.path, first.filename, first.slot, file.filename, file.slot),
				"Download them one slot at a time, into separate directories.",
				map[string]any{"filename": name, "slots": []string{first.slot, file.slot}})
		}
		seen[folded] = *file
	}
	for _, file := range files {
		if info, err := os.Stat(file.path); err == nil && info.IsDir() {
			e := newError(CodeNotWritable, fmt.Sprintf("Cannot write %s: a directory has that name.", file.path),
				"Download into another directory.", map[string]any{"path": file.path, "slot": file.slot})
			return e
		}
		// Lstat, because a link counts as a file even if its target is gone.
		if _, err := os.Lstat(file.path); err == nil && !overwrite {
			return fileExists(file)
		}
	}
	return nil
}

// safeName returns the last part of a name from the API, and false if that
// does not name a file in the download directory.
func safeName(filename string) (string, bool) {
	name := filename
	if runtime.GOOS == "windows" {
		name = strings.ReplaceAll(name, `\`, "/")
		if len(name) >= 2 && name[1] == ':' {
			name = name[2:]
		}
	}
	name = name[strings.LastIndex(name, "/")+1:]
	switch {
	case name == "", name == ".", name == "..", strings.Contains(filename, "\x00"):
		return "", false
	case !filepath.IsLocal(name):
		return "", false // a device name on Windows, such as NUL
	case runtime.GOOS == "windows" && strings.Contains(name, ":"):
		return "", false // a hidden stream of another file
	}
	return name, true
}

// fetch writes one file beside its destination and then gives it its name, so
// a failure leaves no partial file and keeps the one it would have replaced.
func (c *Client) fetch(ctx context.Context, file download, overwrite bool) error {
	details := func() map[string]any {
		return map[string]any{"slot": file.slot, "filename": filepath.Base(file.path)}
	}
	parent := ctx
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stalled := errors.New("it stopped making progress")
	timer := time.AfterFunc(c.stallTimeout, func() { cancel(stalled) })
	defer timer.Stop()

	failed := func(err error) error {
		if parent.Err() != nil {
			return canceled(parent.Err())
		}
		if cause := context.Cause(ctx); cause != nil {
			err = cause
		}
		// Without the address: it gives access to the file while it lasts.
		err = withoutURL(err)
		e := newError(CodeTransportError,
			fmt.Sprintf("The download of %s failed: %v", filepath.Base(file.path), err),
			"Check the connection, then download again.", details())
		e.Err = err
		return e
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, file.url, nil)
	if err != nil {
		return newError(CodeInvalidResponse, "The API returned a download address that is not a URL.", updateHint, details())
	}
	request.Header.Set("User-Agent", c.userAgent)
	response, err := c.http.Do(request)
	if err != nil {
		return failed(err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		e := newError(CodeDownloadFailed,
			fmt.Sprintf("The download link for %s was refused with HTTP %d.", filepath.Base(file.path), response.StatusCode),
			"Links expire. Download again for fresh ones.", details())
		e.Status = response.StatusCode
		return e
	}

	// Not named after the file, whose name may already be as long as allowed.
	temp := filepath.Join(filepath.Dir(file.path), ".iota-hub-"+NewIdempotencyKey()+".part")
	mode := fs.FileMode(0o666)
	replaced, statErr := os.Stat(file.path)
	if statErr == nil {
		mode = 0o600 // the file it replaces may be private; it gets that mode below
	}
	out, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return notWritable(file.path, err)
	}
	defer os.Remove(temp)
	body := &fileReader{file: response.Body, onRead: func(error) { timer.Reset(c.stallTimeout) }}
	_, err = io.Copy(out, body)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		if body.failure() != nil {
			return failed(body.failure())
		}
		return notWritable(file.path, err)
	}

	if overwrite {
		if statErr == nil && runtime.GOOS != "windows" {
			if err := os.Chmod(temp, replaced.Mode().Perm()); err != nil {
				return notWritable(file.path, err)
			}
		}
		err = os.Rename(temp, file.path)
	} else {
		err = publishNew(temp, file.path)
	}
	if errors.Is(err, fs.ErrExist) && !overwrite {
		return fileExists(file)
	}
	if err != nil {
		return notWritable(file.path, err)
	}
	return nil
}

// publishNew gives temp the name path unless something already has it. It
// checks and names in one step, so a file that appeared in the meantime is
// never replaced. (os.Rename would replace it, on Windows too.)
func publishNew(temp, path string) error {
	err := os.Link(temp, path)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	// Some file systems, such as FAT, have no links.
	source, err := os.Open(temp)
	if err != nil {
		return err
	}
	defer source.Close()
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, source)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

func notADirectory(path string) *Error {
	return newError(CodeNotADirectory, path+" is not a directory.",
		"Give a directory to write the files into.", map[string]any{"path": path})
}

func notWritable(path string, err error) *Error {
	e := newError(CodeNotWritable, fmt.Sprintf("Cannot write %s: %v.", path, withoutPath(err)),
		"Check the permissions, or download into another directory.", map[string]any{"path": path})
	e.Err = err
	return e
}

func fileExists(file download) *Error {
	return newError(CodeFileExists, file.path+" already exists.",
		"Download into another directory, or overwrite it.",
		map[string]any{"path": file.path, "slot": file.slot})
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
