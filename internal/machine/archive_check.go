package machine

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"connectrpc.com/connect"

	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/kernel"
)

// What archiving a session does with the files in its worktree. Changes not
// committed go into a checkpoint, which unarchiving restores. Of the files Git
// ignores, caches, build output and copies of the project's own files are
// deleted; any other may be the only copy of something, so the owner is asked
// (CheckArchive), and only what they agreed to delete is deleted.

// buildDirs are folders build tools write to. The name alone proves nothing
// (someone's rendered videos are in an out/ too): see isBuildOutput.
var buildDirs = map[string]bool{"build": true, "out": true, "dist": true, "test-results": true}

// buildConfigs are the files that say a build runs in their folder, besides
// an Xcode project.
var buildConfigs = []string{
	"package.json", "build.gradle", "build.gradle.kts", "project.yml", "Package.swift",
	"Cargo.toml", "pyproject.toml", "setup.py", "CMakeLists.txt", "pom.xml",
}

// How much a file matters to its owner, the most first.
const (
	fileSecret = iota
	fileVideo
	fileDocument // or an installer
	fileOther
)

var fileKinds = map[string]int{
	".pem": fileSecret, ".p12": fileSecret, ".pfx": fileSecret, ".key": fileSecret, ".jks": fileSecret,
	".keystore": fileSecret, ".mobileprovision": fileSecret,
	".mp4": fileVideo, ".mov": fileVideo, ".webm": fileVideo, ".mkv": fileVideo, ".avi": fileVideo, ".m4v": fileVideo,
	".pdf": fileDocument, ".docx": fileDocument, ".xlsx": fileDocument, ".pptx": fileDocument, ".doc": fileDocument,
	".xls": fileDocument, ".ppt": fileDocument, ".pages": fileDocument, ".numbers": fileDocument,
	".psd": fileDocument, ".ai": fileDocument, ".sketch": fileDocument, ".fig": fileDocument,
	".dmg": fileDocument, ".pkg": fileDocument, ".msi": fileDocument, ".msix": fileDocument, ".ipa": fileDocument,
	".apk": fileDocument, ".aab": fileDocument, ".deb": fileDocument, ".rpm": fileDocument, ".appimage": fileDocument,
}

func fileKind(name string) int {
	name = strings.ToLower(name)
	if name == ".env" || strings.HasPrefix(name, ".env.") {
		return fileSecret
	}
	ext := path.Ext(name)
	if kind, ok := fileKinds[ext]; ok && !(ext == ".apk" && strings.Contains(name, "debug")) {
		return kind
	}
	return fileOther
}

// localFiles classifies the entries Git ignores in one worktree.
type localFiles struct {
	repo, root string
	builds     map[string]bool // isBuildOutput, by folder
	tracked    map[string]bool // the blobs of the files Git tracks, once read
}

// mayMatter is which of the ignored entries may not be temporary, the most
// important first. A folder is one entry, except build output: of that, the
// files in it that no build makes for itself.
func (l *localFiles) mayMatter(ctx context.Context, ignored []string) ([]string, error) {
	type item struct {
		rel  string
		kind int
	}
	var found []item
	for _, rel := range ignored {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		full := filepath.Join(l.root, filepath.FromSlash(rel))
		if regenerableInWorktree(l.root, rel) || l.sameInProject(rel) {
			continue
		}
		if !l.inBuildOutput(ctx, rel) {
			hits, err := importantFiles(ctx, full, rel, maxRankedEntries)
			if err != nil {
				return nil, err
			}
			kind := fileOther
			for _, h := range hits {
				kind = min(kind, fileKind(path.Base(h)))
			}
			found = append(found, item{rel, kind})
			continue
		}
		hits, err := importantFiles(ctx, full, rel, 0)
		if err != nil {
			return nil, err
		}
		if hits, err = l.notTracked(ctx, hits); err != nil {
			return nil, err
		}
		for _, h := range hits {
			found = append(found, item{h, fileKind(path.Base(h))})
		}
	}
	slices.SortStableFunc(found, func(a, b item) int { return a.kind - b.kind })
	var out []string
	for _, f := range found {
		out = append(out, f.rel)
	}
	return out, nil
}

// maxRankedEntries bounds the look into a folder that only decides its place
// in the list.
const maxRankedEntries = 5000

// importantFiles are the files at or under rel (full on disk) of a kind that
// matters. An app bundle is build output whole, and caches are skipped.
// limit, unless 0, is how many entries are looked at.
func importantFiles(ctx context.Context, full, rel string, limit int) ([]string, error) {
	var hits []string
	seen := 0
	err := filepath.WalkDir(full, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if seen++; limit > 0 && seen > limit {
			return filepath.SkipAll
		}
		if d.IsDir() {
			if regenerable[d.Name()] || strings.HasSuffix(d.Name(), ".app") {
				return filepath.SkipDir
			}
			return ctx.Err()
		}
		if d.Type().IsRegular() && fileKind(d.Name()) != fileOther {
			sub, err := filepath.Rel(full, p)
			if err != nil {
				return err
			}
			hits = append(hits, path.Join(rel, filepath.ToSlash(sub)))
		}
		return nil
	})
	return hits, err
}

// inBuildOutput: rel is, or is in, a folder of build output.
func (l *localFiles) inBuildOutput(ctx context.Context, rel string) bool {
	parts := strings.Split(strings.TrimSuffix(rel, "/"), "/")
	if !strings.HasSuffix(rel, "/") {
		parts = parts[:len(parts)-1]
	}
	for i, p := range parts {
		if !buildDirs[p] {
			continue
		}
		dir := strings.Join(parts[:i+1], "/")
		is, known := l.builds[dir]
		if !known {
			is = l.isBuildOutput(ctx, dir)
			l.builds[dir] = is
		}
		if is {
			return true
		}
	}
	return false
}

// isBuildOutput: the project tracks a build's configuration beside dir, and
// nothing in dir itself.
func (l *localFiles) isBuildOutput(ctx context.Context, dir string) bool {
	parent := path.Dir(dir)
	args := []string{"ls-files", "-z", "--", ":(literal)" + dir}
	for _, c := range buildConfigs {
		args = append(args, ":(literal)"+path.Join(parent, c))
	}
	entries, err := os.ReadDir(filepath.Join(l.root, filepath.FromSlash(parent)))
	if err != nil {
		return false
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".xcodeproj") {
			args = append(args, ":(literal)"+path.Join(parent, e.Name(), "project.pbxproj"))
		}
	}
	out, err := git(ctx, l.root, args...)
	if err != nil || out == "" {
		return false
	}
	for f := range strings.SplitSeq(out, "\x00") {
		if strings.HasPrefix(f, dir+"/") {
			return false
		}
	}
	return true
}

// notTracked drops the files that are copies of ones Git tracks: a build puts
// a site's own videos and documents in its output.
func (l *localFiles) notTracked(ctx context.Context, files []string) ([]string, error) {
	if len(files) == 0 || len(files) > 1000 {
		return files, nil
	}
	if l.tracked == nil {
		out, err := git(ctx, l.root, "ls-files", "-s", "-z")
		if err != nil {
			return nil, err
		}
		l.tracked = map[string]bool{}
		for e := range strings.SplitSeq(out, "\x00") {
			if f := strings.Fields(e); len(f) > 1 {
				l.tracked[f[1]] = true
			}
		}
	}
	out, err := git(ctx, l.root, append([]string{"hash-object", "--no-filters", "--"}, files...)...)
	if err != nil {
		return nil, err
	}
	oids := strings.Fields(out)
	if len(oids) != len(files) {
		return files, nil
	}
	var left []string
	for i, f := range files {
		if !l.tracked[oids[i]] {
			left = append(left, f)
		}
	}
	return left, nil
}

// maxCompared bounds what is read to tell a copy from the original.
const maxCompared = 64 << 20

// sameInProject: the project's own folder has all of rel, the same.
func (l *localFiles) sameInProject(rel string) bool {
	budget := int64(maxCompared)
	p := filepath.FromSlash(strings.TrimSuffix(rel, "/"))
	return sameFiles(filepath.Join(l.root, p), filepath.Join(l.repo, p), &budget)
}

// sameFiles: b has everything a has, the same.
func sameFiles(a, b string, budget *int64) bool {
	ai, err := os.Lstat(a)
	if err != nil {
		return false
	}
	bi, err := os.Lstat(b)
	if err != nil || ai.Mode().Type() != bi.Mode().Type() {
		return false
	}
	*budget -= 4096
	switch {
	case ai.IsDir():
		entries, err := os.ReadDir(a)
		if err != nil {
			return false
		}
		for _, e := range entries {
			if !sameFiles(filepath.Join(a, e.Name()), filepath.Join(b, e.Name()), budget) {
				return false
			}
		}
		return true
	case ai.Mode().Type() == fs.ModeSymlink:
		at, aErr := os.Readlink(a)
		bt, bErr := os.Readlink(b)
		return aErr == nil && bErr == nil && at == bt
	case ai.Mode().IsRegular():
		if *budget -= ai.Size(); ai.Size() != bi.Size() || *budget < 0 {
			return false
		}
		ab, aErr := os.ReadFile(a)
		bb, bErr := os.ReadFile(b)
		return aErr == nil && bErr == nil && bytes.Equal(ab, bb)
	}
	return false
}

// checkoutFiles is what a session's worktree has that its branch does not.
type checkoutFiles struct {
	branch      string
	uncommitted uint32
	local       []string // see localFiles.mayMatter
	// Why it cannot be removed even with its changes in a checkpoint.
	block error
}

// readCheckout reads the worktree at path of the repository at repo.
func readCheckout(ctx context.Context, repo, path string) (*checkoutFiles, error) {
	gitdir, branch, hasBranch, headOID, _, err := verifyWorktreeOwnership(ctx, repo, path, nil)
	if err != nil {
		return nil, err
	}
	c := &checkoutFiles{branch: branch}
	blocked := func(rel, format string, a ...any) {
		if c.block == nil {
			c.block = kept(connect.CodeAborted, machinev1.WorkspaceBlock_WORKSPACE_BLOCK_CHANGES, rel, format, a...)
		}
	}
	if err := checkIndexFlags(ctx, path, gitdir, headOID); err != nil {
		var k *keptError
		if !errors.As(err, &k) {
			return nil, err
		}
		c.block = err
	}
	if !hasBranch {
		blocked(".", "session checkout is not on a saved branch")
	}
	if _, err := os.Stat(filepath.Join(gitdir, "MERGE_HEAD")); err == nil {
		blocked(".", "a merge is not finished")
	}
	out, err := git(ctx, path, "-c", "core.quotepath=false", "-c", "core.fsmonitor=false",
		"status", "--porcelain=v1", "-z", "-uall", "--ignored=matching", "--ignore-submodules=none")
	if err != nil {
		return nil, err
	}
	var ignored, repos []string
	entries := strings.Split(out, "\x00")
	for i := 0; i < len(entries); i++ {
		e := entries[i]
		if len(e) < 4 {
			continue
		}
		x, y, rel := e[0], e[1], e[3:]
		if x == '!' {
			ignored = append(ignored, rel)
			continue
		}
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			i++ // where it came from follows
		}
		// A repository in the worktree, a submodule or one of its own: a
		// checkpoint has only which commit it is at.
		if st, err := os.Lstat(filepath.Join(path, filepath.FromSlash(rel))); err == nil && st.IsDir() {
			repos = append(repos, strings.TrimSuffix(rel, "/")+"/")
			continue
		}
		c.uncommitted++
		if x != ' ' && x != '?' && y != ' ' {
			blocked(rel, "%q is staged in another version than the file's", rel)
		}
	}
	l := &localFiles{repo: repo, root: path, builds: map[string]bool{}}
	if c.local, err = l.mayMatter(ctx, ignored); err != nil {
		return nil, err
	}
	c.local = append(repos, c.local...)
	return c, nil
}

// readSessionCheckout reads a session's whole worktree at root: a project
// group's is its members', each path under its member's folder, and what is
// beside them in no repository.
func (n *Machine) readSessionCheckout(ctx context.Context, sess *sessionv1.Session, root string) (*checkoutFiles, error) {
	if !kernel.IsGroupSession(sess) {
		repo := n.repoPathForProject(sess.ProjectId)
		if repo == "" {
			return nil, errors.New("missing project repo")
		}
		return readCheckout(ctx, repo, root)
	}
	members, err := n.sessions.GroupMembers(sess)
	if err != nil {
		return nil, err
	}
	all := &checkoutFiles{}
	var mounts []string
	for _, m := range members {
		mounts = append(mounts, m.Mount)
		dir := filepath.Join(root, filepath.FromSlash(m.Mount))
		if _, err := os.Lstat(dir); os.IsNotExist(err) {
			continue
		}
		c, err := readCheckout(ctx, m.Repo, dir)
		if err != nil {
			return nil, err
		}
		all.uncommitted += c.uncommitted
		if all.block == nil {
			all.block = c.block
		}
		for _, f := range c.local {
			all.local = append(all.local, m.Mount+"/"+f)
		}
	}
	strays, err := n.sessions.GroupStrays(sess.SessionId, root, mounts)
	if err != nil {
		return nil, err
	}
	for _, s := range strays {
		if !regenerablePath(s) {
			all.local = append(all.local, s)
		}
	}
	return all, nil
}

// checkArchive is what archiving sess would take with its worktree.
func (n *Machine) checkArchive(ctx context.Context, sess *sessionv1.Session) (*sessionv1.ArchiveCheck, error) {
	check := &sessionv1.ArchiveCheck{SessionId: sess.SessionId}
	root, ok := n.sessionWorktreePath(sess)
	if !ok || n.cfg.WorkspaceMode == "none" {
		return check, nil
	}
	if _, err := os.Lstat(root); os.IsNotExist(err) {
		return check, nil
	}
	c, err := n.readSessionCheckout(ctx, sess, root)
	if err != nil {
		return nil, err
	}
	check.UncommittedFiles, check.LocalFiles = c.uncommitted, c.local
	return check, nil
}
