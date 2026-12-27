package iotahub

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func names(paths []string) string { return fmt.Sprint(baseNames(paths)) }

func TestMapFolder(t *testing.T) {
	elsewhere := makeFolder(t, "x.csv", "fit.txt", "extra.png", "r.JSON")
	for _, test := range []struct {
		name    string
		files   []string
		options func(in func(string) string) FolderOptions // in is a path in the folder
		slots   map[string]string
		// attachments and ignored are lists as fmt prints them.
		attachments, ignored string
	}{
		{"every slot", []string{"a.xlsx", "a.csv", "a.pyote_log.txt", "a.dat", "a.pymovie"}, nil,
			map[string]string{"report": "a.xlsx", "lightcurve": "a.csv", "log": "a.pyote_log.txt", "vizier": "a.dat", "aperture_record": "a.pymovie"}, "[]", "[]"},
		{"case", []string{"A.XLS", "A.CSV", "TangraLOG.TXT", "A.Dat", "A.LC"}, nil,
			map[string]string{"report": "A.XLS", "lightcurve": "A.CSV", "log": "TangraLOG.TXT", "vizier": "A.Dat", "aperture_record": "A.LC"}, "[]", "[]"},
		{"JSON report", []string{"a.json"}, nil, map[string]string{"report": "a.json"}, "[]", "[]"},
		{"attachments by code point, without dotfiles", []string{"r.xlsx", "b.png", "B.png2", "a.txt", "é.png", "noext", ".hidden", ".x.csv"}, nil,
			map[string]string{"report": "r.xlsx"}, "[B.png2 a.txt b.png noext é.png]", "[]"},
		{"no attachments", []string{"r.xlsx", "a.png", "b.txt"},
			func(func(string) string) FolderOptions { return FolderOptions{NoAttachments: true} },
			map[string]string{"report": "r.xlsx"}, "[]", "[a.png b.txt]"},
		{"a chosen file displaces only its slot's candidates", []string{"r.xlsx", "a.csv", "b.csv", "c.png"},
			func(in func(string) string) FolderOptions { return FolderOptions{Lightcurve: in("b.csv")} },
			map[string]string{"report": "r.xlsx", "lightcurve": "b.csv"}, "[c.png]", "[a.csv]"},
		{"chosen from elsewhere", []string{"r.xlsx", "a.csv", "a_log.txt"},
			func(func(string) string) FolderOptions {
				return FolderOptions{Report: filepath.Join(elsewhere, "r.JSON"), Lightcurve: filepath.Join(elsewhere, "x.csv"), Log: filepath.Join(elsewhere, "fit.txt")}
			},
			map[string]string{"report": "r.JSON", "lightcurve": "x.csv", "log": "fit.txt"}, "[]", "[a.csv a_log.txt r.xlsx]"},
		{"a chosen log needs no log in its name", []string{"r.xlsx", "a_log.txt", "fit.txt"},
			func(in func(string) string) FolderOptions { return FolderOptions{Log: in("fit.txt")} },
			map[string]string{"report": "r.xlsx", "log": "fit.txt"}, "[]", "[a_log.txt]"},
		{"a path spelled differently", []string{"r.xlsx", "a.csv"},
			func(in func(string) string) FolderOptions {
				return FolderOptions{Lightcurve: in(".") + "/./a.csv", Attach: []string{in(".") + "/./r.xlsx", in(".") + "/./a.csv"}}
			},
			map[string]string{"report": "r.xlsx", "lightcurve": "a.csv"}, "[]", "[]"},
		{"attach", []string{"r.xlsx", "a.png", "b.png"},
			func(in func(string) string) FolderOptions {
				extra := filepath.Join(elsewhere, "extra.png")
				return FolderOptions{Attach: []string{extra, in("a.png"), extra}}
			},
			map[string]string{"report": "r.xlsx"}, "[a.png b.png extra.png]", "[]"},
		{"attach without attachments", []string{"r.xlsx", "a.png", "b.png"},
			func(in func(string) string) FolderOptions {
				return FolderOptions{NoAttachments: true, Attach: []string{in("b.png"), in("b.png")}}
			},
			map[string]string{"report": "r.xlsx"}, "[b.png]", "[a.png]"},
		{"attach a displaced candidate", []string{"r.xlsx", "a.csv", "b.csv"},
			func(in func(string) string) FolderOptions {
				return FolderOptions{Lightcurve: in("a.csv"), Attach: []string{in("b.csv")}}
			},
			map[string]string{"report": "r.xlsx", "lightcurve": "a.csv"}, "[b.csv]", "[]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			directory := makeFolder(t, test.files...)
			if err := os.MkdirAll(filepath.Join(directory, "sub.csv"), 0o700); err != nil { // folders are skipped
				t.Fatal(err)
			}
			var options FolderOptions
			if test.options != nil {
				options = test.options(func(name string) string { return filepath.Join(directory, name) })
			}
			got, err := MapFolder(directory, options)
			if err != nil {
				t.Fatal(err)
			}
			slotNames := map[string]string{}
			for slot, path := range got.Slots {
				slotNames[slot] = filepath.Base(path)
			}
			if !maps.Equal(slotNames, test.slots) || names(got.Attachments) != test.attachments || names(got.Ignored) != test.ignored || got.Symlinks != nil {
				t.Errorf("slots %v, attachments %v, ignored %v, symlinks %v\nwant %v, %v, %v",
					slotNames, names(got.Attachments), names(got.Ignored), names(got.Symlinks), test.slots, test.attachments, test.ignored)
			}
			// Slots come first and in a fixed order, then the attachments.
			var order []string
			for _, file := range got.Files() {
				order = append(order, file.Slot)
			}
			var want []string
			for _, slot := range []string{"report", "lightcurve", "log", "vizier", "aperture_record"} {
				if test.slots[slot] != "" {
					want = append(want, slot)
				}
			}
			if want = append(want, slices.Repeat([]string{SlotAttachment}, len(got.Attachments))...); !slices.Equal(order, want) {
				t.Errorf("Files() has slots %v, want %v", order, want)
			}
		})
	}
}

// Relative paths start at the working directory, not at the folder.
func TestMapFolderRelativePaths(t *testing.T) {
	directory := makeFolder(t, "r.xlsx", "a.csv")
	t.Chdir(makeFolder(t, "a.csv", "b.png"))
	got, err := MapFolder(directory, FolderOptions{Lightcurve: "a.csv", Attach: []string{"b.png"}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Slots[SlotLightcurve] != "a.csv" || !slices.Equal(got.Attachments, []string{"b.png"}) || names(got.Ignored) != "[a.csv]" {
		t.Errorf("mapping = %+v", got)
	}
}

func TestMapFolderSymlinks(t *testing.T) {
	directory := makeFolder(t, "r.xlsx", "real.png")
	secret := writeFile(t, "secret", "private")
	for link, target := range map[string]string{
		"a.csv": secret, "b.png": filepath.Join(directory, "real.png"), "c.txt": filepath.Join(directory, "gone"), "d": t.TempDir(), ".e": secret,
	} {
		symlink(t, target, filepath.Join(directory, link))
	}
	for _, options := range []FolderOptions{{}, {NoAttachments: true}} {
		got, err := MapFolder(directory, options)
		if err != nil {
			t.Fatal(err)
		}
		if names(got.Symlinks) != "[a.csv b.png c.txt d]" || len(got.Slots) != 1 || len(got.Attachments)+len(got.Ignored) != 1 {
			t.Errorf("mapping = %+v", got)
		}
	}

	// A path the caller names may be a link, and so may the folder.
	link := filepath.Join(t.TempDir(), "folder")
	symlink(t, directory, link)
	got, err := MapFolder(link, FolderOptions{Lightcurve: filepath.Join(directory, "a.csv"), Attach: []string{filepath.Join(directory, "real.png")}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Slots[SlotLightcurve] == "" || names(got.Attachments) != "[real.png]" {
		t.Errorf("mapping = %+v", got)
	}

	symlinked := t.TempDir()
	symlink(t, filepath.Join(directory, "r.xlsx"), filepath.Join(symlinked, "r.xlsx"))
	_, err = MapFolder(symlinked, FolderOptions{})
	wantError(t, err, CodeMissingFiles)
}

func TestMapFolderErrors(t *testing.T) {
	file := writeFile(t, "a.png", "")
	missing := filepath.Join(t.TempDir(), "gone")
	many := append(numbered(26), "r.xlsx")
	for _, test := range []struct {
		name      string
		directory string
		options   FolderOptions
		code      string
		details   map[string]any // some of the expected details
	}{
		{"no report", makeFolder(t, "a.csv"), FolderOptions{}, CodeMissingFiles, map[string]any{"missing": []string{"report"}}},
		{"two light curves", makeFolder(t, "r.xlsx", "b.csv", "a.CSV"), FolderOptions{}, CodeAmbiguousFiles,
			map[string]any{"slot": "lightcurve", "candidates": []string{"a.CSV", "b.csv"}}},
		{"two kinds of report", makeFolder(t, "r.xlsx", "r.json"), FolderOptions{}, CodeAmbiguousFiles,
			map[string]any{"slot": "report", "candidates": []string{"r.json", "r.xlsx"}}},
		{"two aperture records", makeFolder(t, "r.xlsx", "a.lc", "a.pymovie"), FolderOptions{}, CodeAmbiguousFiles, map[string]any{"slot": "aperture_record"}},
		{"ambiguous even with NoAttachments", makeFolder(t, "r.xlsx", "a_log.txt", "b_log.txt"), FolderOptions{NoAttachments: true}, CodeAmbiguousFiles, map[string]any{"slot": "log"}},
		{"wrong extension", makeFolder(t, "r.xlsx"), FolderOptions{Log: file}, CodeInvalidExtension, map[string]any{"slot": "log", "filename": "a.png"}},
		{"chosen file missing", makeFolder(t, "r.xlsx"), FolderOptions{Lightcurve: missing + ".csv"}, CodeMissingFiles, map[string]any{"missing": []string{"lightcurve"}}},
		{"attached file missing", makeFolder(t, "r.xlsx"), FolderOptions{Attach: []string{missing}}, CodeMissingFiles, map[string]any{"missing": []string{"attachment"}}},
		{"attached folder", makeFolder(t, "r.xlsx"), FolderOptions{Attach: []string{t.TempDir()}}, CodeMissingFiles, map[string]any{"missing": []string{"attachment"}}},
		{"not there", missing, FolderOptions{}, CodeNotADirectory, nil},
		{"a file", file, FolderOptions{}, CodeNotADirectory, nil},
		{"below a file", filepath.Join(file, "sub"), FolderOptions{}, CodeNotADirectory, nil},
		{"blocked", makeFolder(t, "r.xlsx", "a.EXE", "b.py"), FolderOptions{}, CodeBlockedAttachment, map[string]any{"files": []string{"a.EXE", "b.py"}}},
		{"too many", makeFolder(t, many...), FolderOptions{}, CodeTooManyAttachments, map[string]any{"count": 26, "max_allowed": 25}},
		{"too large", makeFolder(t, "r.xlsx"), FolderOptions{Attach: []string{sizedFile(t, "a.bin", maxAttachmentBytes+1)}}, CodeAttachmentTooLarge,
			map[string]any{"files": []string{"a.bin"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := MapFolder(test.directory, test.options)
			e := wantError(t, err, test.code)
			if got != nil || e.Hint == "" {
				t.Errorf("mapping %v, hint %q", got, e.Hint)
			}
			for name, want := range test.details {
				if !reflect.DeepEqual(e.Details[name], want) {
					t.Errorf("Details[%s] = %v, want %v", name, e.Details[name], want)
				}
			}
		})
	}
	// What is left out breaks no rule.
	if _, err := MapFolder(makeFolder(t, many...), FolderOptions{NoAttachments: true}); err != nil {
		t.Error(err)
	}
}
