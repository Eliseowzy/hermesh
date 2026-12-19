package projecticon

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// indexPath is the git index of a checkout, following the pointer that a
// worktree's or submodule's .git file is; "" for a folder that is none.
func indexPath(root string) string {
	dot := filepath.Join(root, ".git")
	fi, err := os.Stat(dot)
	if err != nil {
		return ""
	}
	if !fi.IsDir() {
		b, err := os.ReadFile(dot)
		to, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
		if err != nil || !ok {
			return ""
		}
		if dot = filepath.FromSlash(to); !filepath.IsAbs(dot) {
			dot = filepath.Join(root, dot)
		}
	}
	return filepath.Join(dot, "index")
}

// readIndex lists the images in a git index (versions 2 to 4) without
// running git. False for one it cannot read whole: another version, SHA-256
// names, or entries kept in a second file (a split index).
func readIndex(b []byte) ([]file, bool) {
	if len(b) < 32 || string(b[:4]) != "DIRC" {
		return nil, false
	}
	ver, n, off := binary.BigEndian.Uint32(b[4:]), int(binary.BigEndian.Uint32(b[8:])), 12
	if ver < 2 || ver > 4 {
		return nil, false
	}
	var out []file
	var prev []byte
	for range n {
		if off+64 > len(b) {
			return nil, false
		}
		e := b[off:]
		head := 62
		if binary.BigEndian.Uint16(e[60:])&0x4000 != 0 {
			head = 64
		}
		p := e[head:]
		if ver == 4 { // the path as what it shares with the one before
			strip, k := uint64(0), 0
			for {
				if k >= len(p) {
					return nil, false
				}
				c := p[k]
				k++
				strip = strip<<7 | uint64(c&0x7f)
				if c&0x80 == 0 {
					break
				}
				strip++
			}
			z := bytes.IndexByte(p[k:], 0)
			if z < 0 || strip > uint64(len(prev)) {
				return nil, false
			}
			prev = append(prev[:len(prev)-int(strip)], p[k:k+z]...)
			p, off = prev, off+head+k+z+1
		} else {
			z := bytes.IndexByte(p, 0)
			if z < 0 {
				return nil, false
			}
			p, off = p[:z], off+(head+z+8)&^7
		}
		// Only an image, or an icon bundle's manifest, becomes a string.
		if binary.BigEndian.Uint32(e[24:])&0o170000 == 0o100000 && likely(p) {
			out = append(out, file{path: string(p), sha: hex.EncodeToString(e[40:60]), size: int64(binary.BigEndian.Uint32(e[36:]))})
		}
	}
	// The extensions after the entries end just before the checksum, or the
	// entries were not what they were read as.
	for off+8 <= len(b)-sha1.Size {
		if string(b[off:off+4]) == "link" {
			return nil, false
		}
		off += 8 + int(binary.BigEndian.Uint32(b[off+4:]))
	}
	return out, off == len(b)-sha1.Size
}

// parseFiles reads what `git ls-files -s -z` says, for an index readIndex
// does not read.
func parseFiles(out string) (files []file) {
	for l := range strings.SplitSeq(out, "\x00") {
		m, p, _ := strings.Cut(l, "\t")
		if f := strings.Fields(m); len(f) == 3 && strings.HasPrefix(f[0], "100") && likely([]byte(p)) {
			files = append(files, file{path: p, sha: f[1]})
		}
	}
	return files
}

func likely(p []byte) bool {
	i := bytes.LastIndexByte(p, '.')
	if i < 0 || len(p)-i > 5 {
		return false
	}
	switch strings.ToLower(string(p[i:])) {
	case ".svg", ".png", ".ico", ".webp", ".icns", ".jpg", ".jpeg":
		return true
	}
	return bytes.HasSuffix(p, []byte(".icon/icon.json"))
}

// How far a folder without git is walked.
const (
	walkDepth   = 8
	walkEntries = 5000
)

var skipBuilt = map[string]bool{"target": true, "build": true, "dist": true}

// walk lists the images below a folder without git, nearest first. Links are
// not followed.
func walk(root *os.Root) (out []file) {
	type dir struct {
		rel   string
		depth int
	}
	seen := 0
	for q := []dir{{".", 0}}; len(q) > 0 && seen < walkEntries; q = q[1:] {
		d, err := root.Open(filepath.FromSlash(q[0].rel))
		if err != nil {
			continue
		}
		es, _ := d.ReadDir(walkEntries - seen)
		d.Close()
		seen += len(es)
		slices.SortFunc(es, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
		for _, e := range es {
			rel, l := path.Join(q[0].rel, e.Name()), strings.ToLower(e.Name())
			switch {
			case e.IsDir():
				if q[0].depth < walkDepth && !skipDir[l] && !skipBuilt[l] && (l[0] != '.' || l == ".github" || l == ".idea") {
					q = append(q, dir{rel, q[0].depth + 1})
				}
			case e.Type() == 0 && likely([]byte(rel)):
				if fi, err := e.Info(); err == nil {
					out = append(out, file{path: rel, size: fi.Size()})
				}
			}
		}
	}
	return out
}

// regular is a project file's size and time; false for a link out of the
// project or anything that is no plain file.
func regular(root *os.Root, rel string) (fs.FileInfo, bool) {
	fi, err := root.Stat(filepath.FromSlash(rel))
	return fi, err == nil && fi.Mode().IsRegular()
}

// blob is the name git gives these bytes.
func blob(b []byte) string {
	h := sha1.New()
	fmt.Fprint(h, "blob ", strconv.Itoa(len(b)), "\x00")
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}
