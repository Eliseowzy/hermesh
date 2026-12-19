package projecticon

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><circle cx="8" cy="8" r="8" fill="COLOR"/></svg>`

func mark(color string) string { return strings.Replace(svg, "COLOR", color, 1) }

// logo is a PNG with a shape in it.
func logo(side int) []byte {
	m := image.NewNRGBA(image.Rect(0, 0, side, side))
	for y := range side {
		for x := range side {
			if x > y {
				m.Set(x, y, color.NRGBA{200, 40, 40, 255})
			}
		}
	}
	var b bytes.Buffer
	png.Encode(&b, m)
	return b.Bytes()
}

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, s := range files {
		p = filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func git(t testing.TB, root string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "core.autocrlf=false"}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return string(out)
}

func project(t testing.TB, root string) Project {
	return Project{Root: root, Git: func(args ...string) (string, error) { return git(t, root, args...), nil }}
}

func repo(t *testing.T, files map[string]string, init ...string) Project {
	t.Helper()
	root := filepath.Join(t.TempDir(), "acme")
	write(t, root, files)
	git(t, root, append([]string{"init", "-q"}, init...)...)
	git(t, root, "add", "-A")
	return project(t, root)
}

func path1(i *Icon) string {
	if i == nil {
		return ""
	}
	return i.Path
}

func TestLook(t *testing.T) {
	for _, c := range []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"the app's icon before one of an example", map[string]string{"public/favicon.svg": mark("red"), "examples/shop/public/favicon.svg": mark("blue")}, "public/favicon.svg"},
		{"only in an example: not sure", map[string]string{"examples/shop/public/favicon.svg": mark("blue")}, ""},
		{"the project's own name", map[string]string{"docs/acme.svg": mark("red"), "docs/arrow.svg": mark("blue")}, "docs/acme.svg"},
		{"a folder of others' icons", map[string]string{"apps/a/icon.svg": mark("red"), "apps/b/icon.svg": mark("blue"), "apps/c/icon.svg": mark("green"), "apps/d/icon.svg": mark("gray")}, ""},
		{"JetBrains' project icon", map[string]string{"public/favicon.svg": mark("red"), ".idea/icon.svg": mark("blue")}, ".idea/icon.svg"},
		{"dependencies", map[string]string{"vendor/x/logo.svg": mark("red")}, ""},
		{"a word mark, long and thin", map[string]string{"logo.svg": strings.Replace(mark("red"), "0 0 16 16", "0 0 160 16", 1)}, ""},
		{"a blank image", map[string]string{"logo.png": string(blank())}, ""},
		{"a small raster", map[string]string{"logo.png": string(logo(16))}, ""},
		{"the usual colours before the dark variant", map[string]string{"logo-dark.svg": mark("white"), "logo.svg": mark("red")}, "logo.svg"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := repo(t, c.files)
			icon, _, changed := Look(p, Seen{}, false)
			if !changed || path1(icon) != c.want {
				t.Errorf("git: %q, want %q", path1(icon), c.want)
			}
			os.RemoveAll(filepath.Join(p.Root, ".git"))
			if icon, _, _ := Look(p, Seen{}, false); path1(icon) != c.want {
				t.Errorf("without git: %q, want %q", path1(icon), c.want)
			}
		})
	}
}

func blank() []byte {
	var b bytes.Buffer
	png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, 64, 64)))
	return b.Bytes()
}

// What was found is looked for again only when something changed.
func TestLookAgain(t *testing.T) {
	p := repo(t, map[string]string{"public/favicon.svg": mark("red"), "main.go": "package main"})
	_, seen, _ := Look(p, Seen{}, false)
	if _, now, changed := Look(p, seen, false); changed || now != seen {
		t.Fatal("nothing changed")
	}
	// Another file in the index: read, and nothing to look for.
	write(t, p.Root, map[string]string{"other.go": "package main"})
	git(t, p.Root, "add", "-A")
	_, next, changed := Look(p, seen, false)
	if changed || next == seen || next.Images != seen.Images {
		t.Fatal("no image changed", changed, next)
	}
	// An image more.
	write(t, p.Root, map[string]string{"AppIcon.appiconset/icon.svg": mark("blue")})
	git(t, p.Root, "add", "-A")
	icon, seen, changed := Look(p, next, false)
	if !changed || path1(icon) != "AppIcon.appiconset/icon.svg" {
		t.Fatal(changed, path1(icon))
	}
	// The file shown, changed without git being told.
	write(t, p.Root, map[string]string{"AppIcon.appiconset/icon.svg": mark("lightgreen")})
	icon, seen, changed = Look(p, seen, false)
	if !changed || icon == nil || !bytes.Contains(icon.Picture, []byte("lightgreen")) {
		t.Fatal(changed, icon)
	}
	// Removed: the next best.
	os.Remove(filepath.Join(p.Root, "AppIcon.appiconset", "icon.svg"))
	if icon, _, changed := Look(p, seen, false); !changed || path1(icon) != "public/favicon.svg" {
		t.Fatal(changed, path1(icon))
	}
	// Other rules.
	seen.Rules--
	if _, _, changed := Look(p, seen, false); !changed {
		t.Fatal("other rules")
	}
	// The folder is gone (a disk not mounted): what was found stays.
	if _, now, changed := Look(Project{Root: filepath.Join(t.TempDir(), "none")}, seen, true); changed || now != seen {
		t.Fatal("a folder that is gone")
	}
}

// A folder without git is looked through only when asked.
func TestLookWithoutGit(t *testing.T) {
	p := project(t, filepath.Join(t.TempDir(), "acme"))
	write(t, p.Root, map[string]string{"notes.txt": "x"})
	_, seen, _ := Look(p, Seen{}, false)
	write(t, p.Root, map[string]string{"logo.svg": mark("red")})
	if _, _, changed := Look(p, seen, false); changed {
		t.Fatal("looked unasked")
	}
	if icon, _, _ := Look(p, seen, true); path1(icon) != "logo.svg" {
		t.Fatal(path1(icon))
	}
}

// The index as this package reads it is the index as git does, in each version.
func TestIndexAgreesWithGit(t *testing.T) {
	files := map[string]string{"a/very/long/path/shared/by/many/icon.svg": mark("red"), "a/very/long/path/shared/by/many/logo.png": "x", "z.ico": "y", "kept.go": "z", "App.icon/icon.json": "{}", "naïve 图标.svg": mark("blue")}
	for _, v := range []string{"2", "3", "4"} {
		p := repo(t, files)
		if v == "3" { // one entry with more flags makes it version 3
			write(t, p.Root, map[string]string{"later.svg": mark("green")})
			git(t, p.Root, "add", "-N", "later.svg")
		} else {
			git(t, p.Root, "update-index", "--index-version", v)
		}
		b, _ := os.ReadFile(indexPath(p.Root))
		got, ok := readIndex(b)
		if !ok || b[7] != v[0]-'0' {
			t.Fatal("version", v, ok, b[7])
		}
		want := parseFiles(git(t, p.Root, "ls-files", "-s", "-z"))
		same := func(a, b file) bool { return a.path == b.path && a.sha == b.sha }
		if len(want) < 5 || !slices.EqualFunc(got, want, same) {
			t.Error("version", v, got, want)
		}
	}
}

// An index this package does not read is left to git.
func TestIndexLeftToGit(t *testing.T) {
	files := map[string]string{"public/favicon.svg": mark("red"), "main.go": "package main"}
	split := repo(t, files)
	git(t, split.Root, "update-index", "--split-index")
	for name, p := range map[string]Project{"split": split, "sha256": repo(t, files, "--object-format=sha256")} {
		b, _ := os.ReadFile(indexPath(p.Root))
		if _, ok := readIndex(b); ok {
			t.Error(name, "read")
		}
		if icon, _, _ := Look(p, Seen{}, false); path1(icon) != "public/favicon.svg" {
			t.Error(name, path1(icon))
		}
	}
	git(t, split.Root, "update-index", "--no-split-index", "--index-version", "4")
	b, _ := os.ReadFile(indexPath(split.Root))
	for i := range b { // cut short: never a panic
		if _, ok := readIndex(b[:i]); ok {
			t.Error("read", i, "bytes of", len(b))
		}
	}
}

func TestWorktree(t *testing.T) {
	p := repo(t, map[string]string{"public/favicon.svg": mark("red")})
	git(t, p.Root, "commit", "-q", "-m", "x")
	side := filepath.Join(t.TempDir(), "side")
	git(t, p.Root, "worktree", "add", "-q", side)
	if icon, seen, _ := Look(project(t, side), Seen{}, false); path1(icon) != "public/favicon.svg" || seen.IndexLen == 0 {
		t.Fatal(path1(icon), seen)
	}
}

// A link that leaves the project is not followed, with git or without.
func TestLinkOutOfProject(t *testing.T) {
	out := t.TempDir()
	write(t, out, map[string]string{"logo.svg": mark("red")})
	p := repo(t, map[string]string{"public/logo.svg": mark("red")})
	os.RemoveAll(filepath.Join(p.Root, "public"))
	if err := os.Symlink(out, filepath.Join(p.Root, "public")); err != nil {
		t.Skip("no links here:", err)
	}
	if icon, _, _ := Look(p, Seen{}, false); icon != nil {
		t.Error("followed", icon.Path)
	}
	os.RemoveAll(filepath.Join(p.Root, ".git"))
	if icon, _, _ := Look(p, Seen{}, true); icon != nil {
		t.Error("followed without git", icon.Path)
	}
}

func TestChoices(t *testing.T) {
	p := repo(t, map[string]string{"public/favicon.svg": mark("red"), "public/logo.svg": mark("red"), "apps/ios/AppIcon.appiconset/icon.png": string(logo(256)), "examples/x/logo.svg": mark("blue")})
	var got []string
	for _, c := range Choices(p, 12) {
		got = append(got, c.Path)
	}
	// Not the same picture twice, and no unsure one beside sure ones.
	if want := []string{"apps/ios/AppIcon.appiconset/icon.png", "public/favicon.svg"}; !slices.Equal(got, want) {
		t.Error(got)
	}
}

// Frameworks' own icons are told by what git calls them, whatever Windows
// made of their line ends.
func TestDefaults(t *testing.T) {
	if len(defaults) != 2030*8 || isDefault(strings.Repeat("0", 40)) || isDefault("") {
		t.Fatal(len(defaults))
	}
	for i := 0; i < len(defaults); i += 8 {
		if !isDefault(hex.EncodeToString(defaults[i:i+8]) + strings.Repeat("0", 24)) {
			t.Fatal("not found", i)
		}
	}
	next := "<svg fill=\"none\" viewBox=\"0 0 16 16\" xmlns=\"http://www.w3.org/2000/svg\"><path d=\"M14.5 13.5V5.41a1 1 0 0 0-.3-.7L9.8.29A1 1 0 0 0 9.08 0H1.5v13.5A2.5 2.5 0 0 0 4 16h8a2.5 2.5 0 0 0 2.5-2.5m-1.5 0v-7H8v-5H3v12a1 1 0 0 0 1 1h8a1 1 0 0 0 1-1M9.5 5V2.12L12.38 5zM5.13 5h-.62v1.25h2.12V5zm-.62 3h7.12v1.25H4.5zm.62 3h-.62v1.25h7.12V11z\" clip-rule=\"evenodd\" fill=\"#666\" fill-rule=\"evenodd\"/></svg>"
	if !isDefault(blob([]byte(next))) {
		t.Fatal("Next.js' file.svg", blob([]byte(next)))
	}
}

func TestPicture(t *testing.T) {
	size := func(b []byte) int {
		c, err := png.DecodeConfig(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		return c.Width
	}
	if b := picture(logo(1024), ".png"); size(b) != 64 || MediaType(b) != "image/png" {
		t.Error("a large PNG")
	}
	// A 32-bit bitmap in an old icon file becomes a PNG, the right way up.
	ico := func(bits uint16) []byte {
		const w = 64
		b := []byte{0, 0, 1, 0, 1, 0, w, w, 0, 0, 1, 0, byte(bits), 0, 0, 0, 0, 0, 22, 0, 0, 0}
		d := make([]byte, 40+4*w*w+8*w)
		d[0], d[4], d[8], d[12], d[14] = 40, w, 2*w, 1, byte(bits)
		for x := range w { // the first row stored is the lowest: blue
			copy(d[40+4*x:], []byte{255, 0, 0, 255})
		}
		binary.LittleEndian.PutUint32(b[14:], uint32(len(d)))
		return append(b, d...)
	}
	m, err := png.Decode(bytes.NewReader(picture(ico(32), ".ico")))
	if err != nil {
		t.Fatal(err)
	}
	if c := m.At(5, 63).(color.NRGBA); c != (color.NRGBA{0, 0, 255, 255}) {
		t.Error("bitmap", c)
	}
	if b := picture(ico(24), ".ico"); MediaType(b) != "image/x-icon" {
		t.Error("kept as an icon file:", MediaType(b))
	}
	if picture([]byte(mark("red")+strings.Repeat(" ", maxKept)), ".svg") != nil {
		t.Error("too large to keep")
	}
	for _, b := range [][]byte{nil, []byte("\x89PNG"), []byte("icns"), {0, 0, 1, 0, 9, 9}, []byte("RIFF0000WEBPVP8X"), ico(32)[:100]} {
		for _, ext := range []string{".svg", ".png", ".ico"} {
			picture(b, ext) // never a panic
		}
	}
}

func TestCompose(t *testing.T) {
	p := repo(t, map[string]string{
		"ios/AppIcon.icon/icon.json":       `{"fill":{"solid":"srgb:0,0,0,1"},"groups":[{"layers":[{"image-name":"mark.png"}]}]}`,
		"ios/AppIcon.icon/Assets/mark.png": string(logo(1024)),
	})
	icon, _, _ := Look(p, Seen{}, false)
	if path1(icon) != "ios/AppIcon.icon/icon.json" || MediaType(icon.Picture) != "image/svg+xml" || len(icon.Picture) > 16<<10 {
		t.Fatal(path1(icon))
	}
}

// The checks between sessions' turns: the folder of $PROJECT, or this repository's.
func BenchmarkLook(b *testing.B) {
	root := os.Getenv("PROJECT")
	if root == "" {
		root, _ = filepath.Abs("../..")
	}
	p := project(b, root)
	_, seen, _ := Look(p, Seen{}, false)
	b.Run("Unchanged", func(b *testing.B) {
		for b.Loop() {
			Look(p, seen, false)
		}
	})
	b.Run("IndexRewritten", func(b *testing.B) {
		old := seen
		old.IndexAt -= int64(time.Second)
		for b.Loop() {
			Look(p, old, false)
		}
	})
	b.Run("Recognise", func(b *testing.B) {
		for b.Loop() {
			Look(p, Seen{}, false)
		}
	})
	b.Run("Choices", func(b *testing.B) {
		for b.Loop() {
			Choices(p, 12)
		}
	})
}
