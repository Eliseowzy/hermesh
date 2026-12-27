package kernel

// The copies a group session's workspace takes of its root folder's loose files
// (docs/project-groups.md §4.3.2): the files at the root and in the folders on the way to the
// members, plus what the root's .worktreeinclude names. They are the session's own, written to
// freely; a change to one, or a file made beside them, keeps the workspace at release.

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hermeshai/hermesh/internal/kernel/store"
	"github.com/hermeshai/hermesh/internal/kernel/vcs"
)

// CopyStamp is a copy as it was made: a folder, or a file's (or link's) size and time.
type CopyStamp struct {
	Dir     bool  `json:"d,omitempty"`
	Size    int64 `json:"s,omitempty"`
	ModNano int64 `json:"m,omitempty"`
}

func stampOf(fi fs.FileInfo) CopyStamp {
	if fi.IsDir() {
		return CopyStamp{Dir: true}
	}
	return CopyStamp{Size: fi.Size(), ModNano: fi.ModTime().UnixNano()}
}

// WorkspaceCopies is what a group session's workspace copied from the root folder, by path
// in the workspace ("AGENTS.md", "scripts/dev.sh"); nil when nothing.
func (e *Engine) WorkspaceCopies(sessionID string) map[string]CopyStamp {
	b, err := e.st.WorkspaceCopies(sessionID)
	if err != nil || len(b) == 0 {
		return nil
	}
	var m map[string]CopyStamp
	_ = json.Unmarshal(b, &m)
	return m
}

// copyLooseFiles copies the root folder's loose files into a group session's workspace at
// ws, keeping any already there, and writes down what it copied. mounts are where the
// session's members are; all, every member's path in the root, so none is copied whole.
func (e *Engine) copyLooseFiles(sessionID, root, ws string, mounts, all []string) error {
	if root == "" {
		return nil
	}
	made := e.WorkspaceCopies(sessionID)
	if made == nil {
		made = map[string]CopyStamp{}
	}
	inMember := func(rel string) bool {
		for _, m := range all {
			if rel == m || strings.HasPrefix(rel, m+"/") {
				return true
			}
		}
		return false
	}
	var errs []error
	put := func(rel string, src fs.FileInfo) {
		dst := filepath.Join(ws, filepath.FromSlash(rel))
		if _, err := os.Lstat(dst); err == nil {
			return
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			errs = append(errs, err)
			return
		}
		from := filepath.Join(root, filepath.FromSlash(rel))
		var err error
		switch {
		case src.Mode()&fs.ModeSymlink != 0:
			var to string
			if to, err = os.Readlink(from); err == nil {
				err = os.Symlink(to, dst)
			}
		case src.Mode().IsRegular():
			err = vcs.CloneFile(from, dst)
		default:
			return
		}
		if err != nil {
			errs = append(errs, err)
			return
		}
		if fi, err := os.Lstat(dst); err == nil {
			made[rel] = stampOf(fi)
		}
	}
	// The files (not folders) at the root and in each folder on the way to a member.
	dirs := map[string]bool{"": true}
	for _, m := range mounts {
		for d := path.Dir(m); d != "." && d != "/"; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	for d := range dirs {
		entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(d)))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, en := range entries {
			rel := path.Join(d, en.Name())
			if en.IsDir() || en.Name() == ".DS_Store" || inMember(rel) {
				continue
			}
			if fi, err := en.Info(); err == nil {
				put(rel, fi)
			}
		}
	}
	// What .worktreeinclude names, folders whole; never a member's folder or anything in one.
	for _, pat := range rootIncludes(root) {
		matches, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(pat)))
		for _, abs := range matches {
			rel, err := filepath.Rel(root, abs)
			if err != nil || strings.HasPrefix(rel, "..") {
				continue
			}
			_ = filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return nil
				}
				r, _ := filepath.Rel(root, p)
				r = filepath.ToSlash(r)
				if inMember(r) || slicesHasPrefixOf(all, r) {
					if d.IsDir() && inMember(r) {
						return fs.SkipDir
					}
					return nil
				}
				fi, err := d.Info()
				if err != nil {
					return nil
				}
				if d.IsDir() {
					dst := filepath.Join(ws, filepath.FromSlash(r))
					if _, err := os.Lstat(dst); os.IsNotExist(err) {
						if err := os.MkdirAll(dst, fi.Mode().Perm()|0o700); err == nil {
							made[r] = CopyStamp{Dir: true}
						}
					}
					return nil
				}
				put(r, fi)
				return nil
			})
		}
	}
	b, err := json.Marshal(made)
	if err == nil {
		_, err = e.st.Mutate(func(tx *store.Tx) error { return tx.PutWorkspaceCopies(sessionID, b) })
	}
	return errors.Join(append(errs, err)...)
}

// slicesHasPrefixOf: rel is a folder on the way to one of mounts.
func slicesHasPrefixOf(mounts []string, rel string) bool {
	for _, m := range mounts {
		if strings.HasPrefix(m, rel+"/") {
			return true
		}
	}
	return false
}

// rootIncludes are the paths the root folder's .worktreeinclude names, relative to the root
// (a leading or trailing / dropped; negations and comments skipped).
func rootIncludes(root string) []string {
	b, err := os.ReadFile(filepath.Join(root, ".worktreeinclude"))
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' || l[0] == '!' {
			continue
		}
		if l = strings.Trim(l, "/"); l != "" && !strings.HasPrefix(l, "..") {
			out = append(out, l)
		}
	}
	return out
}

// GroupStray is the first thing in a group session's workspace at ws that neither belongs to
// a member nor is a copy as it was made: a file the agent made beside the repositories, or a
// copy it changed. "" when there is none. changed: it is a copy, changed.
func (e *Engine) GroupStray(sessionID, ws string, mounts []string) (rel string, changed bool, err error) {
	copies := e.WorkspaceCopies(sessionID)
	var walk func(dir string) (string, bool, error)
	walk = func(dir string) (string, bool, error) {
		entries, err := os.ReadDir(filepath.Join(ws, filepath.FromSlash(dir)))
		if err != nil {
			return "", false, err
		}
		for _, en := range entries {
			r := path.Join(dir, en.Name())
			if en.Name() == ".DS_Store" || mountIs(mounts, r) {
				continue
			}
			c, isCopy := copies[r]
			if en.IsDir() && (slicesHasPrefixOf(mounts, r) || isCopy && c.Dir || holdsCopy(copies, r)) {
				if s, ch, err := walk(r); s != "" || err != nil {
					return s, ch, err
				}
				continue
			}
			if !isCopy {
				return r, false, nil
			}
			fi, err := en.Info()
			if err != nil {
				return r, false, nil
			}
			if stampOf(fi) != c {
				return r, true, nil
			}
		}
		return "", false, nil
	}
	return walk("")
}

// GroupStrays are all the things GroupStray finds the first of, a folder with "/" at the end.
func (e *Engine) GroupStrays(sessionID, ws string, mounts []string) ([]string, error) {
	var found []string
	skip := slices.Clone(mounts)
	for {
		rel, _, err := e.GroupStray(sessionID, ws, skip)
		if err != nil || rel == "" {
			return found, err
		}
		skip = append(skip, rel)
		if st, err := os.Lstat(filepath.Join(ws, filepath.FromSlash(rel))); err == nil && st.IsDir() {
			rel += "/"
		}
		found = append(found, rel)
	}
}

// holdsCopy: the folder rel has copies in it.
func holdsCopy(copies map[string]CopyStamp, rel string) bool {
	for k := range copies {
		if strings.HasPrefix(k, rel+"/") {
			return true
		}
	}
	return false
}

func mountIs(mounts []string, rel string) bool {
	for _, m := range mounts {
		if m == rel {
			return true
		}
	}
	return false
}
