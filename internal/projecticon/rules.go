package projecticon

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The rules, tuned on 219 GitHub repositories and then checked on 209 others
// (docs/project-icons.md §8.1). Change Rules with them.

// file is an image of the project: its path from the project's folder, with
// slashes on every system, and what git calls its content ("" without git).
type file struct {
	path string
	sha  string
	size int64
}

// candidate is a file that may be the logo: a sure one is shown unasked, any
// other only offered.
type candidate struct {
	file
	score int
	sure  bool
	top   int    // the best score in its family
	app   string // the folder of the app it belongs to
	name  string // its name without size, theme and density: a family of variants
}

// How surely a name means the project's own mark, ready at a small size.
var names = map[string]int{
	"appicon": 92, "appletouchicon": 90, "appletouchiconprecomposed": 88, "appleicon": 90, "logomark": 88, "logoicon": 88, "iconlogo": 86, "brandmark": 86, "brandicon": 86, "projecticon": 86, "siteicon": 82,
	"favicon": 84, "applogo": 82, "androidchrome": 82, "icon": 78, "icons": 60, "logo": 78, "logosquare": 84, "logoonly": 80, "iclauncher": 74, "iclauncherround": 72, "iclauncherweb": 74, "iclauncherplaystore": 76,
	"webicon": 70, "pwa": 70, "iconmaskable": 70, "maskableicon": 70, "mstile": 60, "packageicon": 80, "brand": 60, "mark": 70, "storelogo": 66, "logothumbnail": 76,
}

var exts = map[string]int{".svg": 5, ".png": 4, ".webp": 3, ".icns": 2, ".ico": 0, ".jpg": -4, ".jpeg": -4}

// Folders that never hold the project's own mark.
var skipDir = map[string]bool{"node_modules": true, "vendor": true, "vendors": true, "third_party": true, "thirdparty": true, "third-party": true, "external": true, "bower_components": true, "pods": true, "carthage": true, "site-packages": true, "deriveddata": true, "deps": true}

// Words in a folder's name that say a mark in it is likely another's: offered, not shown.
var otherWord = map[string]bool{"test": true, "tests": true, "testing": true, "testdata": true, "e2e": true, "fixture": true, "fixtures": true, "mock": true, "mocks": true, "example": true, "examples": true, "sample": true, "samples": true, "demo": true, "demos": true, "playground": true,
	"template": true, "templates": true, "starter": true, "starters": true, "plugin": true, "plugins": true, "extension": true, "extensions": true, "integration": true, "integrations": true, "provider": true, "providers": true, "connector": true, "connectors": true, "sponsor": true, "sponsors": true, "partner": true, "partners": true,
	"social": true, "flags": true, "emoji": true, "screenshot": true, "screenshots": true, "swagger": true, "javadoc": true, "storybook": true, "widgetbook": true, "skills": true, "addons": true, "themes": true, "old": true, "legacy": true, "archive": true, "deprecated": true, "node": false}

var goodDir = map[string]bool{"public": true, "app": true, "static": true, "asset": true, "assets": true, "brand": true, "branding": true, ".github": true, "resources": true, "res": true, "image": true, "images": true, "img": true, "imgs": true, "icon": true, "icons": true, "logo": true, "logos": true, "media": true, "art": true, "artwork": true, "favicon": true, "favicons": true, "build": true, "wwwroot": true, "graphics": true}

// Sizes, themes and densities in a name: they make variants of one image.
var variant = regexp.MustCompile(`(?i)([-_@. (]*\b(\d+([x*]\d+)?(px|pt|w|@\d+x)?|[1-4]x|light|dark|black|white|default|colou?r|mono|monochrome|rounded?|transparent|small|large|big|min|full|main|final|new|hi-?res|hd|v\d+|marketing|any|maskable)\b\)*)+$`)
var notAlnum = regexp.MustCompile(`[^a-z0-9]+`)
var underscore = strings.NewReplacer("_", "-", "~", "-")

// The folders an app's resources lie in, below the app's own.
var inner = map[string]bool{"src": true, "main": true, "public": true, "static": true, "asset": true, "assets": true, "res": true, "resources": true, "images": true, "img": true, "icons": true, "icon": true, "logo": true, "logos": true, "media": true, "app": true, "web": true, "wwwroot": true, "brand": true, "branding": true, "favicon": true, "favicons": true}

// Folders that say where in a repository an app is, not whose it is.
var structure = map[string]bool{"apps": true, "packages": true, "frontend": true, "client": true, "ui": true, "gui": true, "desktop": true, "mobile": true, "website": true, "site": true, "www": true, "docs": true, "doc": true, "documentation": true, "ios": true, "android": true, "macos": true, "windows": true, "linux": true, "runner": true, "console": true, "dashboard": true,
	"electron": true, "src-tauri": true, "tauri": true, "composeapp": true, "androidmain": true, "packaging": true, "installer": true, "_static": true, "server": true, "extra": true, "common": true, "shared": true, "core": true, "admin": true}

var sizeDir = regexp.MustCompile(`^(\d+(x\d+)?(@\d+x)?|scalable|hicolor|mipmap.*|drawable.*|values.*|.*\.(xcassets|imageset|appiconset|icon|lproj))$`)
var hashed = regexp.MustCompile(`[-.]([0-9a-f]{8,}|[0-9a-f]*\d[0-9a-f]*[a-f][0-9a-f]{4,})$`)
var tile = regexp.MustCompile(`(?i)^(square|wide)\d+x\d+logo.*$`)

// sure is the least score of a logo shown unasked.
const sure = 52

var marks = []string{"logo", "icon", "mark", "favicon"}

func squash(s string) string { return notAlnum.ReplaceAllString(strings.ToLower(s), "") }

func bare(stem string) string {
	s := hashed.ReplaceAllString(underscore.Replace(stem), "")
	if tile.MatchString(s) {
		return "storelogo"
	}
	if v := variant.ReplaceAllString(s, ""); v != "" {
		s = v
	}
	return squash(s)
}

func judge(f file, own []string) (c candidate, ok bool) {
	ext := strings.ToLower(path.Ext(f.path))
	e, isImage := exts[ext]
	bundle := strings.HasSuffix(f.path, ".icon/icon.json")
	if !isImage && !bundle || f.size == 0 || f.size > maxFile {
		return c, false
	}
	if f.path == ".idea/icon.svg" || f.path == ".idea/icon.png" {
		return candidate{file: f, score: 1000, name: "idea"}, true
	}
	segs := strings.Split(f.path, "/")
	dirs := segs[:len(segs)-1]
	stem := strings.TrimSuffix(segs[len(segs)-1], path.Ext(f.path))
	far, bonus, app := 0, 0, 0
	for i, d := range dirs {
		d = strings.ToLower(d)
		if skipDir[d] {
			return c, false
		}
		if goodDir[d] {
			bonus = 4
		}
		switch size := sizeDir.MatchString(d); {
		case size:
		case inner[d]:
			far++
		case structure[d]:
			far, app = far+2, i+1
		case slices.Contains(own, squash(d)):
			far, app = far+2, i+1
		default:
			far, app = far+7, i+1
		}
		for _, w := range strings.FieldsFunc(d, func(r rune) bool { return r == '-' || r == '_' || r == '.' || r == ' ' }) {
			if otherWord[w] {
				far += 30
				break
			}
		}
	}
	dir := ""
	if len(dirs) > 0 {
		dir = strings.ToLower(dirs[len(dirs)-1])
	}
	name := bare(stem)
	base := names[name]
	switch {
	case strings.HasSuffix(dir, ".appiconset"):
		set := bare(strings.TrimSuffix(dir, ".appiconset"))
		base, name = 80, "set:"+set
		if set == "appicon" {
			base = 94
		}
	case bundle:
		set := bare(strings.TrimSuffix(dir, ".icon"))
		base, name = 72, "bundle:"+set
		if set == "appicon" || slices.Contains(own, set) {
			base = 88
		}
	case strings.Contains(f.path, ".icon/Assets/"), strings.HasSuffix(dir, ".symbolset"):
		return c, false // one layer of a bundle is not the icon
	case base == 0:
		for _, o := range own {
			r, pre := strings.CutPrefix(name, o)
			l, suf := strings.CutSuffix(name, o)
			switch {
			case name == o:
				base = max(base, 74)
			case pre && names[r] > 0:
				base = max(base, names[r])
			case suf && names[l] > 0:
				base = max(base, names[l])
			case pre && slices.ContainsFunc(marks, func(m string) bool { return strings.HasPrefix(r, m) }):
				base = max(base, 60) // acme-mark-ink
			}
			for _, m := range marks {
				if l, ok := strings.CutSuffix(name, m); ok && len(l) > 1 && strings.HasPrefix(o, l) {
					base = max(base, 64) // nu_logo of nushell
				}
			}
		}
		if base == 0 {
			for _, w := range marks {
				if strings.HasPrefix(name, w) || strings.HasSuffix(name, w) {
					base = 40
				}
			}
		}
	}
	if base == 0 {
		return c, false
	}
	return candidate{file: f, score: base + e + bonus - far, app: strings.Join(dirs[:app], "/"), name: name}, true
}

// ownNames is what the project calls itself: its folder's and its remote's name, and their first word.
func ownNames(all ...string) []string {
	var out []string
	for _, s := range all {
		w := strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune("-_. ", r) })
		if len(w) == 0 {
			continue
		}
		for _, v := range []string{squash(s), squash(w[0])} {
			if len(v) > 2 && !slices.Contains(out, v) && names[v] == 0 {
				out = append(out, v)
			}
		}
	}
	return out
}

// rank orders the files by how likely each is the logo, variants of one image together. It opens none.
func rank(files []file, own []string, isDefault func(sha string) bool) [][]candidate {
	fam := map[string][]candidate{}
	for _, f := range files {
		if c, ok := judge(f, own); ok && !isDefault(f.sha) {
			k := c.app + "\x00" + c.name
			fam[k] = append(fam[k], c)
		}
	}
	// The same name in four or more sibling folders is a collection, whose items' marks are not its own.
	like := map[string]int{}
	patterns := func(c candidate, do func(string)) {
		if c.app == "" {
			return
		}
		d := strings.Split(c.app, "/")
		for i := range d {
			if !structure[strings.ToLower(d[i])] {
				do(strings.Join(d[:i], "/") + "/*/" + strings.Join(d[i+1:], "/") + "\x00" + c.name)
			}
		}
	}
	for _, v := range fam {
		patterns(v[0], func(p string) { like[p]++ })
	}
	out := make([][]candidate, 0, len(fam))
	for _, v := range fam {
		many, top := false, 0
		for _, c := range v {
			top = max(top, c.score)
		}
		patterns(v[0], func(p string) { many = many || like[p] > 3 })
		for i := range v {
			if many {
				v[i].score -= 30
			}
			v[i].top = top
			if many {
				v[i].top -= 30
			}
			v[i].sure = v[i].top >= sure
		}
		slices.SortFunc(v, func(a, b candidate) int {
			if better(a, b) {
				return -1
			}
			return 1
		})
		out = append(out, v)
	}
	slices.SortFunc(out, func(x, y []candidate) int {
		a, b := x[0], y[0]
		if a.top != b.top {
			return b.top - a.top
		}
		if len(a.path) != len(b.path) {
			return len(a.path) - len(b.path)
		}
		return strings.Compare(a.path, b.path)
	})
	return out
}

// Variants that are not how the logo usually looks.
var special = regexp.MustCompile(`(?i)(tinted|mono|white|black|dark|template|foreground|background|nightly|debug|dev|beta|maskable|inverted|reversed|outline)`)
var dims = regexp.MustCompile(`(\d+(?:\.\d+)?)(?:x\d+(?:\.\d+)?)?(?:@(\d)x)?`)

// fit says how well a variant suits a small picture, 0 best: its usual colours first, then 120 to 512 pixels.
func fit(c candidate) int {
	stem := strings.TrimSuffix(path.Base(c.path), path.Ext(c.path))
	n := 0
	if special.MatchString(stem) {
		n = 100
	}
	if strings.EqualFold(path.Ext(c.path), ".svg") {
		return n
	}
	px := 0.0
	for _, m := range dims.FindAllStringSubmatch(stem, -1) {
		v, _ := strconv.ParseFloat(m[1], 64)
		if k, err := strconv.ParseFloat(m[2], 64); err == nil {
			v *= k
		}
		px = max(px, v)
	}
	switch {
	case strings.Contains(c.path, "xxxhdpi"):
		px = 192
	case strings.Contains(c.path, "xxhdpi"):
		px = 144
	case strings.Contains(c.path, "hdpi"), strings.Contains(c.path, "mdpi"):
		px = 72
	}
	switch {
	case px >= 120 && px <= 512:
	case px == 0 && c.size < 200<<10:
		n++
	case px > 512 || px == 0:
		n += 2
	case px >= 64:
		n += 3
	default:
		n += 4
	}
	return n
}

// better says which of two variants to take.
func better(a, b candidate) bool {
	if x, y := fit(a), fit(b); x/100 != y/100 {
		return x < y
	}
	if a.score != b.score {
		return a.score > b.score
	}
	if x, y := fit(a), fit(b); x != y {
		return x < y
	}
	if a.size != b.size {
		return a.size > b.size
	}
	return a.path < b.path
}
