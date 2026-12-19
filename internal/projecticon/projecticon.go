// Package projecticon finds the icon a project's own files hold, for the apps
// to show beside its name (docs/project-icons.md). It goes by file names,
// folders and the images themselves; nothing leaves the machine.
package projecticon

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Rules numbers the recognition rules: what was found by others is looked
// for again. Raise it with any change to what is found or how it is drawn.
const Rules = 1

// Project is a folder to look in.
type Project struct {
	Root string
	// What else the project calls itself, as its id and its remote's name
	// are; asked only once its files are looked at.
	Names func() []string
	// Git runs git in the folder, for an index this package does not read.
	Git func(args ...string) (string, error)
}

func (p Project) names() []string {
	all := []string{filepath.Base(p.Root)}
	if p.Names != nil {
		all = append(all, p.Names()...)
	}
	return ownNames(all...)
}

// Icon is an image found in a project.
type Icon struct {
	Path    string // from the project's folder, with slashes
	Sure    bool   // sure enough to show unasked
	Picture []byte // see MediaType
}

// Hash names a picture's content.
func Hash(picture []byte) string {
	h := sha256.Sum256(picture)
	return hex.EncodeToString(h[:16])
}

// Seen is what a look at a project went by, kept to tell whether anything
// changed since.
type Seen struct {
	Rules             int
	IndexAt, IndexLen int64  // 0 without git
	Images            string // digest of the images git keeps
	// The file shown: it may change without git being told.
	File            string `json:",omitempty"`
	FileAt, FileLen int64  `json:",omitempty"`
}

// Look finds the icon to show, nil for none. It stops at once, with changed
// false, when nothing changed since last: at the index's time and size, or
// else at the list of images in it. A folder without git has no such sign:
// it is looked through the first time, and when again is set.
func Look(p Project, last Seen, again bool) (icon *Icon, now Seen, changed bool) {
	again = again || last.Rules != Rules
	now = Seen{Rules: Rules, File: last.File}
	index := indexPath(p.Root)
	if fi, err := os.Stat(index); index != "" && err == nil {
		now.IndexAt, now.IndexLen = fi.ModTime().UnixNano(), fi.Size()
	} else {
		index = ""
	}
	stamp := func() {
		now.FileAt, now.FileLen = 0, 0
		if fi, err := os.Stat(filepath.Join(p.Root, filepath.FromSlash(now.File))); now.File != "" && err == nil {
			now.FileAt, now.FileLen = fi.ModTime().UnixNano(), fi.Size()
		}
	}
	stamp()
	now.Images = last.Images
	if !again && now == last {
		return nil, last, false
	}
	root, err := os.OpenRoot(p.Root)
	if err != nil {
		return nil, last, false // moved or not mounted: what was found stays
	}
	defer root.Close()
	files := list(p, root, index)
	if index != "" {
		now.Images = digest(files)
	}
	if !again && index != "" && last.IndexLen != 0 && now.Images == last.Images && now.FileAt == last.FileAt && now.FileLen == last.FileLen {
		return nil, now, false
	}
	found := find(files, p.names(), root, 1, 24)
	if len(found) > 0 {
		icon, now.File = &found[0], found[0].Path
	} else {
		now.File = ""
	}
	stamp()
	return icon, now, true
}

// Choices lists the icons to offer, best first; unsure ones only where none
// is sure.
func Choices(p Project, want int) []Icon {
	root, err := os.OpenRoot(p.Root)
	if err != nil {
		return nil
	}
	defer root.Close()
	index := indexPath(p.Root)
	if _, err := os.Stat(index); err != nil {
		index = ""
	}
	return find(list(p, root, index), p.names(), root, want, 40)
}

// list is the project's images: those git keeps, or those in a folder
// without it.
func list(p Project, root *os.Root, index string) []file {
	if index == "" {
		return walk(root)
	}
	b, err := os.ReadFile(index)
	if err != nil {
		return nil
	}
	files, ok := readIndex(b)
	if !ok {
		out, err := p.Git("ls-files", "-s", "-z")
		if err != nil {
			return nil
		}
		files = parseFiles(out)
	}
	// Git leaves the size out of an entry it wrote within the same tick as the file.
	for i := range files {
		if files[i].size == 0 {
			if fi, ok := regular(root, files[i].path); ok {
				files[i].size = fi.Size()
			}
		}
	}
	return files
}

func digest(files []file) string {
	h := sha256.New()
	for _, f := range files {
		io.WriteString(h, f.sha+" "+f.path+"\n")
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// find gives the best icons, best first, opening no more than budget files;
// with want 1, only a sure one.
func find(files []file, own []string, root *os.Root, want, budget int) (out []Icon) {
	have := map[string]bool{}
	opened := 0
	for _, family := range rank(files, own, isDefault) {
		if len(out) == want || !family[0].sure && (want == 1 || len(out) > 0 && out[0].Sure) {
			break
		}
		for i, x := range family {
			if i == 3 || opened == budget {
				break
			}
			opened++
			pic := open(root, x.file)
			if pic == nil {
				continue
			}
			if h := Hash(pic); !have[h] {
				have[h] = true
				out = append(out, Icon{Path: x.path, Sure: x.sure, Picture: pic})
			}
			break
		}
	}
	return out
}

// open is a file's picture; nil for one that is no icon or a framework's own.
func open(root *os.Root, f file) []byte {
	b := read(root, f.path)
	if f.sha == "" {
		if strings.HasSuffix(strings.ToLower(f.path), ".svg") {
			b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) // as git keeps it
		}
		if isDefault(blob(b)) {
			return nil
		}
	}
	if strings.HasSuffix(f.path, ".json") {
		b = compose(b, func(name string) []byte { return read(root, path.Join(path.Dir(f.path), "Assets", name)) })
		if len(b) > maxKept {
			return nil
		}
		return b
	}
	return picture(b, strings.ToLower(path.Ext(f.path)))
}

// read reads a project's file; nil for a link out of the project and for
// anything too large or no plain file.
func read(root *os.Root, rel string) []byte {
	if fi, ok := regular(root, rel); !ok || fi.Size() > maxFile {
		return nil
	}
	b, err := root.ReadFile(filepath.FromSlash(rel))
	if err != nil {
		return nil
	}
	return b
}

// defaults.bin: the first 8 bytes of what git calls each of 2,030 icons that
// frameworks and their generators put in new projects (Vite, Next.js,
// Flutter, …), sorted.
//
//go:embed defaults.bin
var defaults []byte

func isDefault(sha string) bool {
	if len(sha) < 16 {
		return false
	}
	k, err := hex.DecodeString(sha[:16])
	if err != nil {
		return false
	}
	i := sort.Search(len(defaults)/8, func(i int) bool { return bytes.Compare(defaults[8*i:8*i+8], k) >= 0 })
	return 8*i < len(defaults) && bytes.Equal(defaults[8*i:8*i+8], k)
}
