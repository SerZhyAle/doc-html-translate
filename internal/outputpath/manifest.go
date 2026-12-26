package outputpath

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"doc-html-translate/internal/filedoengine"
	"doc-html-translate/internal/fsutil"
)

// deleteFiles is replaceable by tests and routes converter-owned removals through FileDO.
var deleteFiles = filedoengine.DeleteFiles

// ManifestName records the relative paths of the files the converter created inside an output
// directory. Rebuilds and GUI deletion remove only entries listed here so user-authored files
// saved inside the output folder survive.
const ManifestName = ".doc-html-translate.files"

const manifestSchema = 1

// Manifest is the JSON content of ManifestName.
type Manifest struct {
	SchemaVersion int      `json:"schemaVersion"`
	Files         []string `json:"files"`
}

// Snapshot records the files and directories that existed in an output directory right before a
// build began writing, so cleanup preserves untouched user data and manifest generation records
// only files created or replaced by the run.
type Snapshot struct {
	Files map[string]fileStamp
	Dirs  map[string]struct{}
}

type fileStamp struct {
	size    int64
	modTime time.Time
	mode    fs.FileMode
	id      fileID
	hasID   bool
}

// HasFiles reports whether any non-control file existed when the snapshot was taken.
func (s Snapshot) HasFiles() bool { return len(s.Files) > 0 }

func (s Snapshot) unchanged(rel, full string, info fs.FileInfo) bool {
	old, ok := s.Files[keyForRel(rel)]
	if !ok {
		return false
	}
	if info.Size() != old.size || !info.ModTime().Equal(old.modTime) || info.Mode() != old.mode {
		return false
	}
	if old.hasID {
		curID, ok := readFileID(full)
		if !ok || curID != old.id {
			return false
		}
	}
	return true
}

// ReadManifest loads ManifestName from dir. ok is false when the file is absent, corrupt, not a
// file list, or uses a schema newer than this build knows - callers treat !ok conservatively and
// do not delete unknown files.
func ReadManifest(dir string) (m Manifest, ok bool, err error) {
	data, rerr := os.ReadFile(filepath.Join(dir, ManifestName))
	if errors.Is(rerr, os.ErrNotExist) {
		return Manifest{}, false, nil
	}
	if rerr != nil {
		return Manifest{}, false, rerr
	}
	var parsed Manifest
	if json.Unmarshal(data, &parsed) != nil || parsed.SchemaVersion > manifestSchema || parsed.Files == nil {
		return Manifest{}, false, nil
	}
	return parsed, true, nil
}

// WriteManifest writes the normalized, sorted, deduplicated list of converter-created files
// atomically to ManifestName inside dir.
func WriteManifest(dir string, files []string) error {
	seen := make(map[string]struct{}, len(files))
	clean := make([]string, 0, len(files))
	for _, f := range files {
		rel, ok := normalizeRel(f)
		if !ok || isRootControl(rel) {
			continue
		}
		k := keyForRel(rel)
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		clean = append(clean, rel)
	}
	sort.Strings(clean)
	data, err := json.MarshalIndent(Manifest{SchemaVersion: manifestSchema, Files: clean}, "", "  ")
	if err != nil {
		return err
	}
	p := filepath.Join(dir, ManifestName)
	if err := fsutil.WriteFile(p, data, 0o644); err != nil {
		return err
	}
	hideFile(p)
	return nil
}

// CaptureSnapshot inspects dir without following symlinks and records every existing
// non-control file (with its identity and metadata) and every subdirectory.
func CaptureSnapshot(dir string) (Snapshot, error) {
	snap := Snapshot{
		Files: make(map[string]fileStamp),
		Dirs:  make(map[string]struct{}),
	}
	err := filepath.WalkDir(dir, func(full string, d fs.DirEntry, werr error) error {
		if werr != nil {
			if errors.Is(werr, os.ErrNotExist) && samePath(dir, full) {
				return nil
			}
			return werr
		}
		if samePath(dir, full) {
			return nil
		}
		relFS, err := filepath.Rel(dir, full)
		if err != nil {
			return err
		}
		rel, ok := normalizeRel(relFS)
		if !ok {
			return nil
		}
		if d.IsDir() {
			snap.Dirs[keyForRel(rel)] = struct{}{}
			return nil
		}
		if isRootControl(rel) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		id, hasID := readFileID(full)
		snap.Files[keyForRel(rel)] = fileStamp{
			size:    info.Size(),
			modTime: info.ModTime(),
			mode:    info.Mode(),
			id:      id,
			hasID:   hasID,
		}
		return nil
	})
	return snap, err
}

// WriteManifestDiff writes ManifestName containing every non-control file in dir that was
// created or changed relative to snap.
func WriteManifestDiff(dir string, snap Snapshot) error {
	var files []string
	err := filepath.WalkDir(dir, func(full string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if samePath(dir, full) || d.IsDir() {
			return nil
		}
		relFS, err := filepath.Rel(dir, full)
		if err != nil {
			return err
		}
		rel, ok := normalizeRel(relFS)
		if !ok || isRootControl(rel) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if snap.unchanged(rel, full, info) {
			return nil
		}
		files = append(files, rel)
		return nil
	})
	if err != nil {
		return err
	}
	return WriteManifest(dir, files)
}

// HeldError reports a recorded output file another program keeps open, so it cannot be deleted.
type HeldError struct{ Path string }

func (e *HeldError) Error() string {
	return e.Path + " is open in another program - close it and try again"
}

// CheckRemovable returns a *HeldError for the first file of dir's file list that cannot be
// deleted right now. It changes nothing: a clear that would stop halfway is refused while the
// old result is still whole.
func CheckRemovable(dir string) error {
	m, ok, err := ReadManifest(dir)
	if err != nil || !ok {
		return err
	}
	for _, entry := range m.Files {
		rel, valid := normalizeRel(entry)
		if !valid || isRootControl(rel) {
			continue
		}
		if full, safe := safeJoinInside(dir, rel); safe && heldOpen(full) {
			return &HeldError{Path: full}
		}
	}
	return nil
}

// ClearOwned deletes only files recorded in ManifestName (plus parent directories that become
// empty) while leaving control files, keep entries, and any file not listed in the manifest
// untouched. When no valid manifest exists, nothing is deleted and hadManifest is false. A
// listed file another program holds open fails the call before anything is deleted.
func ClearOwned(dir string, keep ...string) (keptExtra int, hadManifest bool, err error) {
	return ClearOwnedContext(context.Background(), dir, keep...)
}

// ClearOwnedContext is ClearOwned with cancellation context for FileDO engine calls.
// Per WINDOWS-FILE-ENGINE rule 16, it falls back to os.Remove ONLY on *filedoengine.FallbackErr,
// never on structured operational failures or cancellation.
func ClearOwnedContext(ctx context.Context, dir string, keep ...string) (keptExtra int, hadManifest bool, err error) {
	m, ok, rerr := ReadManifest(dir)
	if rerr != nil {
		return 0, false, rerr
	}
	if !ok {
		kept, _ := countNonControlFiles(dir)
		return kept, false, nil
	}
	if herr := CheckRemovable(dir); herr != nil {
		return 0, true, herr
	}

	type ownedTarget struct {
		rel  string
		full string
	}
	var targets []ownedTarget
	for _, entry := range m.Files {
		rel, valid := normalizeRel(entry)
		if !valid || isRootControl(rel) || isKeptRoot(rel, keep) {
			continue
		}
		full, safe := safeJoinInside(dir, rel)
		if !safe {
			continue
		}
		if _, lerr := os.Lstat(full); errors.Is(lerr, os.ErrNotExist) {
			continue
		}
		targets = append(targets, ownedTarget{rel: rel, full: full})
	}

	pruneDirs := make(map[string]string) // normalized key -> slash rel path
	var firstErr error
	if len(targets) > 0 {
		paths := make([]string, len(targets))
		for i, t := range targets {
			paths[i] = t.full
		}
		derr := deleteFiles(ctx, paths)
		if derr == nil {
			for _, t := range targets {
				addParentDirs(pruneDirs, t.rel)
			}
		} else {
			var fb *filedoengine.FallbackErr
			if errors.As(derr, &fb) {
				for _, t := range targets {
					if rerr := os.Remove(t.full); rerr == nil {
						addParentDirs(pruneDirs, t.rel)
					} else if !errors.Is(rerr, os.ErrNotExist) && firstErr == nil {
						firstErr = rerr
					}
				}
			} else {
				for _, t := range targets {
					if _, lerr := os.Lstat(t.full); errors.Is(lerr, os.ErrNotExist) {
						addParentDirs(pruneDirs, t.rel)
					}
				}
				firstErr = filedoengine.LocalizeOpErr(derr)
			}
		}
	}
	pruneEmptyDirs(dir, pruneDirs)
	kept, _ := countNonControlFiles(dir)
	return kept, true, firstErr
}

// RemoveOwned deletes the converter-created files recorded in ManifestName, prunes directories
// that become empty, and removes the converter control files while leaving user files and the
// directory itself intact. Refuses when no valid manifest exists.
func RemoveOwned(dir string) error {
	return RemoveOwnedContext(context.Background(), dir)
}

// RemoveOwnedContext is RemoveOwned with cancellation context for FileDO engine calls.
func RemoveOwnedContext(ctx context.Context, dir string) error {
	_, hadManifest, err := ClearOwnedContext(ctx, dir)
	if err != nil {
		return err
	}
	if !hadManifest {
		return errors.New("output has no file list")
	}
	var controls []string
	for _, name := range []string{MarkerName, ManifestName, LockName} {
		p := filepath.Join(dir, name)
		if _, lerr := os.Lstat(p); errors.Is(lerr, os.ErrNotExist) {
			continue
		}
		controls = append(controls, p)
	}
	if len(controls) == 0 {
		return nil
	}
	derr := deleteFiles(ctx, controls)
	if derr == nil {
		return nil
	}
	var fb *filedoengine.FallbackErr
	if errors.As(derr, &fb) {
		var firstErr error
		for _, p := range controls {
			if rerr := os.Remove(p); rerr != nil && !errors.Is(rerr, os.ErrNotExist) && firstErr == nil {
				firstErr = rerr
			}
		}
		return firstErr
	}
	return filedoengine.LocalizeOpErr(derr)
}

// ExtraFiles counts non-control files in dir that are not recorded in ManifestName. When no
// valid manifest exists, manifestKnown is false and count is the total non-control file count.
func ExtraFiles(dir string) (count int, manifestKnown bool, err error) {
	m, ok, rerr := ReadManifest(dir)
	if rerr != nil {
		return 0, false, rerr
	}
	owned := make(map[string]struct{}, len(m.Files))
	if ok {
		for _, entry := range m.Files {
			if rel, valid := normalizeRel(entry); valid {
				owned[keyForRel(rel)] = struct{}{}
			}
		}
	}
	extra := 0
	err = filepath.WalkDir(dir, func(full string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if samePath(dir, full) || d.IsDir() {
			return nil
		}
		relFS, err := filepath.Rel(dir, full)
		if err != nil {
			return err
		}
		rel, valid := normalizeRel(relFS)
		if !valid || isRootControl(rel) {
			return nil
		}
		if ok {
			if _, isOwned := owned[keyForRel(rel)]; isOwned {
				return nil
			}
		}
		extra++
		return nil
	})
	return extra, ok, err
}

// ClearNew deletes every file in dir that was created or changed relative to snap (except root
// names in keep) and removes newly created subdirectories that become empty. Used when rolling
// back a failed or stopped build without harming pre-existing user files.
func ClearNew(dir string, snap Snapshot, keep ...string) error {
	var files []struct {
		rel  string
		full string
		info fs.FileInfo
	}
	dirs := make(map[string]string)

	err := filepath.WalkDir(dir, func(full string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if samePath(dir, full) {
			return nil
		}
		relFS, err := filepath.Rel(dir, full)
		if err != nil {
			return err
		}
		rel, valid := normalizeRel(relFS)
		if !valid {
			return nil
		}
		if d.IsDir() {
			k := keyForRel(rel)
			if _, existed := snap.Dirs[k]; !existed {
				dirs[k] = rel
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		files = append(files, struct {
			rel  string
			full string
			info fs.FileInfo
		}{rel: rel, full: full, info: info})
		return nil
	})
	if err != nil {
		return err
	}

	var firstErr error
	for _, f := range files {
		if isKeptRoot(f.rel, keep) {
			continue
		}
		if !isRootControl(f.rel) && snap.unchanged(f.rel, f.full, f.info) {
			continue
		}
		if rerr := os.Remove(f.full); rerr != nil && !errors.Is(rerr, os.ErrNotExist) && firstErr == nil {
			firstErr = rerr
		}
	}
	pruneEmptyDirs(dir, dirs)
	return firstErr
}

func countNonControlFiles(dir string) (int, error) {
	n := 0
	err := filepath.WalkDir(dir, func(full string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if samePath(dir, full) || d.IsDir() {
			return nil
		}
		relFS, err := filepath.Rel(dir, full)
		if err != nil {
			return err
		}
		rel, valid := normalizeRel(relFS)
		if !valid || isRootControl(rel) {
			return nil
		}
		n++
		return nil
	})
	return n, err
}

func normalizeRel(raw string) (string, bool) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if s == "" || strings.HasPrefix(s, "/") || filepath.IsAbs(raw) || (len(s) >= 2 && s[1] == ':') {
		return "", false
	}
	cleaned := path.Clean(s)
	if cleaned == "" || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	return cleaned, true
}

func safeJoinInside(dir, rel string) (string, bool) {
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if !containsOrEqual(dir, full) || samePath(dir, full) {
		return "", false
	}
	// Refuse to cross a symlink, junction or non-directory ancestor inside dir.
	cur := dir
	parts := strings.Split(rel, "/")
	for i := 0; i < len(parts)-1; i++ {
		cur = filepath.Join(cur, parts[i])
		info, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return "", false
			}
			return "", false
		}
		if info.Mode()&os.ModeSymlink != 0 || info.Mode()&os.ModeIrregular != 0 || !info.IsDir() {
			return "", false
		}
	}
	return full, true
}

func addParentDirs(dst map[string]string, rel string) {
	for parent := path.Dir(rel); parent != "." && parent != "/" && parent != ""; parent = path.Dir(parent) {
		dst[keyForRel(parent)] = parent
	}
}

func pruneEmptyDirs(dir string, dirs map[string]string) {
	if len(dirs) == 0 {
		return
	}
	list := make([]string, 0, len(dirs))
	for _, rel := range dirs {
		list = append(list, rel)
	}
	sort.Slice(list, func(i, j int) bool {
		return len(list[i]) > len(list[j])
	})
	for _, rel := range list {
		if full, safe := safeJoinInside(dir, rel); safe {
			_ = os.Remove(full)
		}
	}
}

func keyForRel(rel string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(rel)
	}
	return rel
}

func isRootControl(rel string) bool {
	if strings.Contains(rel, "/") {
		return false
	}
	return sameName(rel, LockName) || sameName(rel, MarkerName) || sameName(rel, ManifestName)
}

func isKeptRoot(rel string, keep []string) bool {
	if strings.Contains(rel, "/") {
		return false
	}
	for _, k := range keep {
		if sameName(rel, k) {
			return true
		}
	}
	return false
}
