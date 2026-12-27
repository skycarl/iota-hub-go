package iotahub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

type linked struct{ slot, filename string }

// newDownloadHub lists files whose links lead to storage. By default storage
// answers "new <filename>".
func newDownloadHub(t *testing.T, storage http.HandlerFunc, files ...linked) (c *Client, api, s3 *testServer) {
	t.Helper()
	s3 = serve(t, func(w http.ResponseWriter, r *http.Request, _ recorded) {
		if storage != nil {
			storage(w, r)
			return
		}
		io.WriteString(w, "new "+r.URL.Query().Get("name"))
	})
	api = serve(t, func(w http.ResponseWriter, _ *http.Request, r recorded) {
		links := []map[string]any{}
		for i, file := range files {
			links = append(links, map[string]any{"slot": file.slot, "filename": file.filename, "size_bytes": 1, "expires_in": 60,
				"url": fmt.Sprintf("%s/bucket/%d?signature=private&name=%s", s3.URL, i, strings.NewReplacer("\\", "%5C", "\x00", "%00", " ", "+").Replace(file.filename))})
		}
		id := "observation_id"
		if strings.HasPrefix(r.call(), "GET /events/") {
			id = "event_id"
		}
		w.Write(mustJSON(map[string]any{id: "x", "files": links, "expires_in": 60}))
	})
	c, _ = newTestClient(t, api.URL)
	return c, api, s3
}

// contents maps the names in a directory to what they hold.
func contents(t *testing.T, directory string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, entry := range entries {
		if entry.IsDir() {
			got[entry.Name()] = "directory"
			continue
		}
		data, err := os.ReadFile(filepath.Join(directory, entry.Name()))
		if err != nil {
			data = []byte("unreadable")
		}
		got[entry.Name()] = string(data)
	}
	return got
}

func wantContents(t *testing.T, directory string, want map[string]string) {
	t.Helper()
	if got := contents(t, directory); !maps.Equal(got, want) {
		t.Errorf("the directory holds %q, want %q", got, want)
	}
}

func TestDownloadFiles(t *testing.T) {
	files := []linked{{"report", "a.xlsx"}, {"damit", "b.png"}, {"damit", "sub/c.png"}}
	for _, test := range []struct {
		source Source
		slot   string
		call   string
		want   []string
	}{
		{SourceObservation, "", "GET /observations/id-1/files", []string{"a.xlsx", "b.png", "c.png"}},
		{SourceEvent, "", "GET /events/id-1/files", []string{"a.xlsx", "b.png", "c.png"}},
		{SourceEvent, "damit", "GET /events/id-1/files", []string{"b.png", "c.png"}},
	} {
		t.Run(string(test.source)+" "+test.slot, func(t *testing.T) {
			c, api, s3 := newDownloadHub(t, nil, files...)
			directory := filepath.Join(t.TempDir(), "new", "folder")
			var messages []string
			got, err := c.DownloadFiles(t.Context(), test.source, "id-1", directory,
				DownloadOptions{Slot: test.slot, Progress: func(m string) { messages = append(messages, m) }})
			if err != nil {
				t.Fatal(err)
			}
			var paths []string
			for _, name := range test.want {
				paths = append(paths, filepath.Join(directory, name))
			}
			if !slices.Equal(got, paths) || !slices.Equal(api.calls(), []string{test.call}) || len(messages) != len(test.want) {
				t.Errorf("paths %v after %v with progress %q", got, api.calls(), messages)
			}
			if held := contents(t, directory); len(held) != len(test.want) || held["c.png"] != "new sub/c.png" {
				t.Errorf("the directory holds %q", held)
			}
			for _, r := range s3.requests() {
				if text := fmt.Sprint(r.Header, r.Query); r.Method != "GET" || strings.Contains(text, testSecret) || r.Header.Get("X-API-Key") != "" {
					t.Errorf("storage was sent %s with %s", r.Method, text)
				}
			}
		})
	}
}

func TestDownloadNothing(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "new")
	c, _, _ := newDownloadHub(t, nil)
	other, _, _ := newDownloadHub(t, nil, linked{"report", "a.xlsx"})
	for _, get := range []func() ([]string, error){
		func() ([]string, error) {
			return c.DownloadFiles(t.Context(), SourceEvent, "e", directory, DownloadOptions{})
		},
		func() ([]string, error) {
			return other.DownloadFiles(t.Context(), SourceEvent, "e", directory, DownloadOptions{Slot: "damit"})
		},
	} {
		if got, err := get(); len(got) != 0 || err != nil {
			t.Errorf("got %v, %v", got, err)
		}
		if _, err := os.Lstat(directory); !os.IsNotExist(err) {
			t.Errorf("the directory was made: %v", err)
		}
	}
}

// All of these are found before anything is requested or written.
func TestDownloadPreflight(t *testing.T) {
	windows := runtime.GOOS == "windows"
	for _, test := range []struct {
		name      string
		files     []linked
		existing  string // a file, or a directory if it ends in a slash
		overwrite bool
		code      string // "" for success
	}{
		{"empty name", []linked{{"log", ""}}, "", false, CodeDownloadFailed},
		{"dot", []linked{{"log", "."}}, "", false, CodeDownloadFailed},
		{"parent", []linked{{"log", ".."}}, "", true, CodeDownloadFailed},
		{"ends in parent", []linked{{"log", "a/.."}}, "", false, CodeDownloadFailed},
		{"ends in a separator", []linked{{"log", "a/"}}, "", false, CodeDownloadFailed},
		{"NUL", []linked{{"log", "a\x00b"}}, "", false, CodeDownloadFailed},
		{"NUL before the separator", []linked{{"log", "a\x00/b"}}, "", false, CodeDownloadFailed},
		{"escape", []linked{{"log", "../../b.txt"}}, "", false, ""},
		{"absolute", []linked{{"log", "/etc/b.txt"}}, "", false, ""},
		{"backslash at the end", []linked{{"log", `a\`}}, "", false, map[bool]string{true: CodeDownloadFailed}[windows]},
		{"device", []linked{{"log", "NUL"}}, "", false, map[bool]string{true: CodeDownloadFailed}[windows]},
		{"stream", []linked{{"log", "a.txt:b"}}, "", false, map[bool]string{true: CodeDownloadFailed}[windows]},
		{"same name", []linked{{"log", "a.txt"}, {"report", "a.txt"}}, "", true, CodeDownloadFailed},
		{"same name but for case", []linked{{"log", "a.TXT"}, {"report", "x/A.txt"}}, "", true, CodeDownloadFailed},
		{"exists", []linked{{"log", "new.txt"}, {"report", "a.xlsx"}}, "a.xlsx", false, CodeFileExists},
		{"overwrite", []linked{{"log", "new.txt"}, {"report", "a.xlsx"}}, "a.xlsx", true, ""},
		{"directory", []linked{{"log", "new.txt"}, {"report", "a.xlsx"}}, "a.xlsx/", false, CodeNotWritable},
		{"overwrite directory", []linked{{"log", "new.txt"}, {"report", "a.xlsx"}}, "a.xlsx/", true, CodeNotWritable},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, _, s3 := newDownloadHub(t, nil, test.files...)
			directory := t.TempDir()
			before := map[string]string{}
			if name, isDir := strings.CutSuffix(test.existing, "/"); isDir {
				os.Mkdir(filepath.Join(directory, name), 0o700)
				before[name] = "directory"
			} else if name != "" {
				os.WriteFile(filepath.Join(directory, name), []byte("old"), 0o600)
				before[name] = "old"
			}
			got, err := c.DownloadFiles(t.Context(), SourceEvent, "e", directory, DownloadOptions{Overwrite: test.overwrite})
			if test.code == "" {
				if err != nil || len(got) != len(test.files) || len(contents(t, directory)) != len(test.files) {
					t.Fatalf("got %v, %v", got, err)
				}
				for i, path := range got {
					data, _ := os.ReadFile(path)
					if filepath.Dir(path) != directory || string(data) != "new "+test.files[i].filename {
						t.Errorf("%s holds %q", path, data)
					}
				}
				return
			}
			e := wantError(t, err, test.code)
			if len(got) != 0 || len(s3.requests()) != 0 || e.Hint == "" || e.Kind() != KindOther {
				t.Errorf("got %v after %d downloads; error %+v", got, len(s3.requests()), e)
			}
			wantContents(t, directory, before)
		})
	}
}

func TestDownloadDirectory(t *testing.T) {
	file := writeFile(t, "a", "old")
	c, _, _ := newDownloadHub(t, nil, linked{"log", "a.txt"})
	for name, directory := range map[string]string{"a file": file, "below a file": filepath.Join(file, "sub")} {
		t.Run(name, func(t *testing.T) {
			_, err := c.DownloadFiles(t.Context(), SourceEvent, "e", directory, DownloadOptions{})
			wantError(t, err, CodeNotADirectory)
		})
	}
	_, err := c.DownloadFiles(t.Context(), "both", "e", t.TempDir(), DownloadOptions{})
	wantError(t, err, CodeUsageError)
}

func TestDownloadOntoSymlink(t *testing.T) {
	for _, dangling := range []bool{false, true} {
		target := writeFile(t, "target.txt", "old")
		if dangling {
			target += ".gone"
		}
		directory := t.TempDir()
		link := filepath.Join(directory, "a.txt")
		symlink(t, target, link)
		c, _, s3 := newDownloadHub(t, nil, linked{"log", "a.txt"})
		_, err := c.DownloadFiles(t.Context(), SourceEvent, "e", directory, DownloadOptions{})
		wantError(t, err, CodeFileExists)
		if len(s3.requests()) != 0 {
			t.Error("the link was noticed only after the download")
		}

		// Overwriting replaces the link and leaves its target alone.
		if _, err := c.DownloadFiles(t.Context(), SourceEvent, "e", directory, DownloadOptions{Overwrite: true}); err != nil {
			t.Fatal(err)
		}
		if info, err := os.Lstat(link); err != nil || !info.Mode().IsRegular() {
			t.Errorf("the link is still there: %v, %v", info, err)
		}
		wantContents(t, directory, map[string]string{"a.txt": "new a.txt"})
		data, err := os.ReadFile(target)
		if dangling && !os.IsNotExist(err) || !dangling && string(data) != "old" {
			t.Errorf("dangling %v: the target holds %q, %v", dangling, data, err)
		}
	}
}

// Something takes the name while the file is on its way.
func TestDownloadNameTakenMeanwhile(t *testing.T) {
	for _, test := range []struct {
		name string
		take func(t *testing.T, path string)
		left string
	}{
		{"file", func(_ *testing.T, path string) { os.WriteFile(path, []byte("other"), 0o600) }, "other"},
		{"directory", func(_ *testing.T, path string) { os.Mkdir(path, 0o700) }, "directory"},
		{"dangling link", func(t *testing.T, path string) { symlink(t, path+".gone", path) }, "unreadable"},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := t.TempDir()
			path := filepath.Join(directory, "a.txt")
			if test.name == "dangling link" {
				symlink(t, "x", filepath.Join(t.TempDir(), "probe")) // skips here, not in the handler
			}
			c, _, _ := newDownloadHub(t, func(w http.ResponseWriter, _ *http.Request) {
				test.take(t, path)
				io.WriteString(w, "new")
			}, linked{"log", "a.txt"})
			_, err := c.DownloadFiles(t.Context(), SourceEvent, "e", directory, DownloadOptions{})
			wantError(t, err, CodeFileExists)
			wantContents(t, directory, map[string]string{"a.txt": test.left})
		})
	}
}

func TestDownloadFailures(t *testing.T) {
	partial := func(w http.ResponseWriter) {
		w.Header().Set("Content-Length", "1000")
		io.WriteString(w, "part")
		w.(http.Flusher).Flush()
	}
	for _, test := range []struct {
		name    string
		storage func(w http.ResponseWriter, r *http.Request, cancel func())
		code    string
		status  int
	}{
		{"refused", func(w http.ResponseWriter, _ *http.Request, _ func()) { w.WriteHeader(403) }, CodeDownloadFailed, 403},
		{"storage down", func(w http.ResponseWriter, _ *http.Request, _ func()) { w.WriteHeader(503) }, CodeDownloadFailed, 503},
		{"redirect", func(w http.ResponseWriter, _ *http.Request, _ func()) {
			w.Header().Set("Location", "/elsewhere?signature=private")
			w.WriteHeader(307)
		}, CodeDownloadFailed, 307},
		{"no answer", func(http.ResponseWriter, *http.Request, func()) { panic(http.ErrAbortHandler) }, CodeTransportError, 0},
		{"cut off", func(w http.ResponseWriter, _ *http.Request, _ func()) { partial(w); panic(http.ErrAbortHandler) }, CodeTransportError, 0},
		{"stalled", func(w http.ResponseWriter, r *http.Request, _ func()) { partial(w); <-r.Context().Done() }, CodeTransportError, 0},
		{"canceled", func(w http.ResponseWriter, r *http.Request, cancel func()) {
			partial(w)
			cancel()
			<-r.Context().Done()
		}, CodeTransportError, 0},
	} {
		for _, overwrite := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, overwrite %v", test.name, overwrite), func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				c, api, s3 := newDownloadHub(t, func(w http.ResponseWriter, r *http.Request) {
					if strings.HasSuffix(r.URL.Path, "/0") {
						// net/http itself repeats a request that fails on a reused connection.
						w.Header().Set("Connection", "close")
						io.WriteString(w, "first")
						return
					}
					test.storage(w, r, cancel)
				}, linked{"report", "1.xlsx"}, linked{"log", "2.txt"}, linked{"log", "3.txt"})
				if test.name == "stalled" {
					c.stallTimeout = 200 * time.Millisecond
				}
				directory := t.TempDir()
				want := map[string]string{"1.xlsx": "first"}
				if overwrite {
					os.WriteFile(filepath.Join(directory, "2.txt"), []byte("old"), 0o600)
					want["2.txt"] = "old"
				}
				got, err := c.DownloadFiles(ctx, SourceObservation, "o", directory, DownloadOptions{Overwrite: overwrite})
				e := wantError(t, err, test.code)
				if test.name == "canceled" {
					wantCanceled(t, err)
				} else if e.Status != test.status || e.Details["slot"] != "log" || e.Details["filename"] != "2.txt" || e.Hint == "" {
					t.Errorf("error = %+v", e)
				}
				// The file that was finished stays and is reported.
				if !slices.Equal(got, []string{filepath.Join(directory, "1.xlsx")}) {
					t.Errorf("got %v", got)
				}
				wantContents(t, directory, want)
				if len(s3.requests()) != 2 || len(api.requests()) != 1 {
					t.Errorf("%d downloads and %d API calls, want no retry", len(s3.requests()), len(api.requests()))
				}
				for err := err; err != nil; err = errors.Unwrap(err) {
					for _, verb := range []string{"%v", "%+v", "%#v"} {
						if text := fmt.Sprintf(verb, err); strings.Contains(text, "signature") || strings.Contains(text, "bucket") {
							t.Errorf("the error shows the link: %s", text)
						}
					}
				}
			})
		}
	}
}

func TestDownloadBadLink(t *testing.T) {
	for _, link := range []string{"", "http://bad host/?signature=private", "nowhere://x/?signature=private"} {
		hub := serveAnswers(t, answer{status: 200, body: string(mustJSON(map[string]any{"event_id": "e", "expires_in": 1,
			"files": []any{map[string]any{"slot": "log", "filename": "a.txt", "size_bytes": 1, "expires_in": 1, "url": link}}}))})
		c, _ := newTestClient(t, hub.URL)
		directory := t.TempDir()
		_, err := c.DownloadFiles(t.Context(), SourceEvent, "e", directory, DownloadOptions{})
		if err == nil || strings.Contains(err.Error(), "signature") {
			t.Errorf("%q: err = %v", link, err)
		}
		wantContents(t, directory, map[string]string{})
	}
}

// Where a link cannot be made, the file is copied. A copy that fails must not
// keep the name. (A directory cannot be linked or read.)
func TestPublishNewCleansUp(t *testing.T) {
	directory := t.TempDir()
	if err := publishNew(t.TempDir(), filepath.Join(directory, "a.txt")); err == nil {
		t.Error("a directory was published")
	}
	wantContents(t, directory, map[string]string{})
}

func TestOverwriteKeepsMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such modes")
	}
	path := writeFile(t, "a.txt", "old") // mode 0600
	c, _, _ := newDownloadHub(t, nil, linked{"log", "a.txt"})
	if _, err := c.DownloadFiles(t.Context(), SourceEvent, "e", filepath.Dir(path), DownloadOptions{Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v", info.Mode(), err)
	}
	wantContents(t, filepath.Dir(path), map[string]string{"a.txt": "new a.txt"})
}

// While it downloads, the replacement of a private file must be private too.
func TestOverwriteKeepsFilePrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no permission bits")
	}
	directory := t.TempDir()
	path := filepath.Join(directory, "a.csv")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	var during []os.FileMode
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/files") {
			fmt.Fprintf(w, `{"observation_id":"o","expires_in":1,"files":[{"slot":"lightcurve","filename":"a.csv","size_bytes":3,"url":"http://%s/a","expires_in":1}]}`, r.Host)
			return
		}
		w.Write([]byte("new"))
		w.(http.Flusher).Flush()
		for range 100 {
			if parts, _ := filepath.Glob(filepath.Join(directory, ".iota-hub-*")); len(parts) == 1 {
				if info, err := os.Stat(parts[0]); err == nil {
					during = append(during, info.Mode().Perm())
				}
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}))
	defer server.Close()
	client, err := New("key", WithBaseURL(server.URL))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.DownloadFiles(t.Context(), SourceObservation, "o", directory, DownloadOptions{Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	if len(during) != 1 || during[0] != 0o600 {
		t.Errorf("mode while downloading = %v, want 0600", during)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("final file: %v, %v", info, err)
	}
}
