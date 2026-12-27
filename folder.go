package iotahub

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// slots are the slots that take one file, in the order they are uploaded.
var slots = []string{SlotReport, SlotLightcurve, SlotLog, SlotVizier, SlotApertureRecord}

// slotExtensions are the file types the Hub accepts in each slot.
var slotExtensions = map[string][]string{
	SlotReport:         {".xlsx", ".xls", ".json"},
	SlotLightcurve:     {".csv"},
	SlotLog:            {".txt"},
	SlotVizier:         {".dat"},
	SlotApertureRecord: {".lc", ".pymovie"},
}

// FolderOptions changes how [MapFolder] picks files. A path given for a slot
// is used instead of a file from the folder.
type FolderOptions struct {
	Report         string
	Lightcurve     string
	Log            string
	Vizier         string
	ApertureRecord string
	// NoAttachments leaves out the files that fit no slot.
	NoAttachments bool
	// Attach adds attachments from anywhere, even with NoAttachments.
	Attach []string
}

// FolderMapping is what [MapFolder] found. All of its files are paths.
type FolderMapping struct {
	// Slots maps each filled slot to its file.
	Slots       map[string]string
	Attachments []string
	// Ignored are files that are not uploaded: other candidates for a slot
	// set in the options, or all extra files with NoAttachments.
	Ignored []string
	// Symlinks are symbolic links. They are never uploaded, because a link can
	// point at a private file elsewhere.
	Symlinks []string
}

// Files lists the slot files and then the attachments, for
// [Client.SubmitFiles].
func (m *FolderMapping) Files() []File {
	var files []File
	for _, slot := range slots {
		if path, ok := m.Slots[slot]; ok {
			files = append(files, File{Slot: slot, Path: path})
		}
	}
	for _, path := range m.Attachments {
		files = append(files, File{Slot: SlotAttachment, Path: path})
	}
	return files
}

// MapFolder decides which file of a folder goes in which slot, by extension:
// one .xlsx, .xls or .json report, and at most one .csv light curve, .txt log
// with "log" in its name, .dat VizieR file and .lc or .pymovie aperture
// record. All other files become attachments. It skips subfolders, files whose
// name starts with a dot, and symbolic links.
//
// It never guesses: two candidates for a slot are an error, ambiguous_files,
// which the options settle.
func MapFolder(directory string, options FolderOptions) (*FolderMapping, error) {
	entries, symlinks, err := listFolder(directory)
	if err != nil {
		return nil, err
	}
	mapping := &FolderMapping{Slots: map[string]string{}, Symlinks: symlinks}
	chosen := map[string]string{
		SlotReport: options.Report, SlotLightcurve: options.Lightcurve, SlotLog: options.Log,
		SlotVizier: options.Vizier, SlotApertureRecord: options.ApertureRecord,
	}

	// Paths are compared resolved, so "./dir/a.csv" is the folder's "a.csv".
	claimed := map[string]bool{}
	displaced := map[string]bool{}
	for _, slot := range slots {
		var candidates []string
		for _, entry := range entries {
			if fitsSlot(slot, entry) {
				candidates = append(candidates, entry)
			}
		}
		if path := chosen[slot]; path != "" {
			if err := checkChosen(slot, path); err != nil {
				return nil, err
			}
			mapping.Slots[slot] = path
			claimed[resolved(path)] = true
			for _, candidate := range candidates {
				displaced[resolved(candidate)] = true
			}
			continue
		}
		if len(candidates) > 1 {
			names := baseNames(candidates)
			return nil, newError(CodeAmbiguousFiles,
				fmt.Sprintf("%d files could be the %s: %s.", len(names), slot, strings.Join(names, ", ")),
				"Name the one you mean. Each observation needs its own folder.",
				map[string]any{"slot": slot, "candidates": names})
		}
		if len(candidates) == 1 {
			mapping.Slots[slot] = candidates[0]
			claimed[resolved(candidates[0])] = true
		}
	}
	if mapping.Slots[SlotReport] == "" {
		return nil, newError(CodeMissingFiles,
			fmt.Sprintf("%s has no report file (one .xlsx, .xls or .json file).", directory),
			"Add the report to the folder, or name it.",
			map[string]any{"missing": []string{SlotReport}, "directory": directory})
	}

	attached := map[string]bool{}
	for _, entry := range entries {
		path := resolved(entry)
		switch {
		case claimed[path]:
		case options.NoAttachments || displaced[path]:
			mapping.Ignored = append(mapping.Ignored, entry)
		default:
			attached[path] = true
			mapping.Attachments = append(mapping.Attachments, entry)
		}
	}
	for _, extra := range options.Attach {
		path := resolved(extra)
		if claimed[path] || attached[path] {
			continue
		}
		attached[path] = true
		mapping.Attachments = append(mapping.Attachments, extra)
		mapping.Ignored = slices.DeleteFunc(mapping.Ignored, func(entry string) bool {
			return resolved(entry) == path
		})
	}
	// A link the caller named is uploaded after all.
	mapping.Symlinks = slices.DeleteFunc(mapping.Symlinks, func(link string) bool {
		return slices.ContainsFunc(mapping.Files(), func(file File) bool {
			return absolute(file.Path) == absolute(link)
		})
	})
	if err := checkFiles(mapping.Files()); err != nil {
		return nil, err
	}
	return mapping, nil
}

func listFolder(directory string) (files, symlinks []string, err error) {
	info, err := os.Stat(directory)
	if err == nil && !info.IsDir() || errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return nil, nil, newError(CodeNotADirectory, directory+" is not a directory.",
			"Give the folder that holds one observation's files.", map[string]any{"path": directory})
	}
	var entries []os.DirEntry
	if err == nil {
		entries, err = os.ReadDir(directory)
	}
	if err != nil {
		e := newError(CodeMissingFiles,
			fmt.Sprintf("Cannot read the folder %s: %v.", directory, withoutPath(err)),
			"Check the folder's permissions.",
			map[string]any{"missing": []string{SlotReport}, "directory": directory})
		e.Err = err
		return nil, nil, e
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		path := filepath.Join(directory, entry.Name())
		if entry.Type()&fs.ModeSymlink != 0 {
			symlinks = append(symlinks, path)
			continue
		}
		// A file that vanished since the listing is left out.
		if info, err := os.Stat(path); err == nil && isFile(info) {
			files = append(files, path)
		}
	}
	return files, symlinks, nil
}

func fitsSlot(slot, path string) bool {
	name := strings.ToLower(filepath.Base(path))
	return slices.Contains(slotExtensions[slot], filepath.Ext(name)) &&
		(slot != SlotLog || strings.Contains(name, "log"))
}

// checkChosen checks only the extension of a file the caller named. The rule
// that a log has "log" in its name is for telling files apart.
func checkChosen(slot, path string) error {
	allowed := slotExtensions[slot]
	if slices.Contains(allowed, strings.ToLower(filepath.Ext(path))) {
		return nil
	}
	return newError(CodeInvalidExtension,
		fmt.Sprintf("%s is not a %s file: the Hub accepts %s in that slot.", filepath.Base(path), slot, strings.Join(allowed, ", ")),
		"Choose a "+allowed[0]+" file.",
		map[string]any{"slot": slot, "filename": filepath.Base(path), "allowed_extensions": slices.Clone(allowed)})
}

// isFile accepts more than regular files, because files that OneDrive syncs
// can report as irregular.
func isFile(info fs.FileInfo) bool {
	return info.Mode()&(fs.ModeDir|fs.ModeDevice|fs.ModeNamedPipe|fs.ModeSocket) == 0
}

func absolute(path string) string {
	if full, err := filepath.Abs(path); err == nil {
		return full
	}
	return path
}

func resolved(path string) string {
	path = absolute(path)
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	return path
}

func baseNames(paths []string) []string {
	var names []string
	for _, path := range paths {
		names = append(names, filepath.Base(path))
	}
	return names
}
