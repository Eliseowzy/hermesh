package projecticon

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path"
	"strconv"
	"strings"
)

// layerSide is the most pixels a bundle's raster layer keeps in the composed picture.
const layerSide = 128

// spec is a value that an Icon Composer file gives for one appearance.
type spec[T any] struct {
	Appearance string
	Value      T
}

type fill struct {
	Solid  string
	Auto   string   `json:"automatic-gradient"`
	Linear []string `json:"linear-gradient"`
}

// UnmarshalJSON takes the keywords ("automatic", "none", …) as no fill of its own.
func (f *fill) UnmarshalJSON(b []byte) error {
	type plain fill
	if len(b) == 0 || b[0] != '{' {
		return nil
	}
	return json.Unmarshal(b, (*plain)(f))
}

func (f *fill) colors() []string {
	if f == nil {
		return nil
	}
	var out []string
	for _, c := range append([]string{f.Solid, f.Auto}, f.Linear...) {
		if c := cssColor(c); c != "" {
			out = append(out, c)
		}
	}
	return out
}

type composer struct {
	Fill   *fill
	Fills  []spec[fill] `json:"fill-specializations"`
	Groups []struct {
		Hidden bool
		Layers []struct {
			Image    string         `json:"image-name"`
			Images   []spec[string] `json:"image-name-specializations"`
			Hidden   bool
			Fill     *fill
			Fills    []spec[fill] `json:"fill-specializations"`
			Opacity  *float64
			Position struct {
				Scale float64
				Move  []float64 `json:"translation-in-points"`
			}
		}
		Position struct {
			Scale float64
			Move  []float64 `json:"translation-in-points"`
		}
	}
}

func usual[T any](v *T, s []spec[T]) *T {
	for i := range s {
		if s[i].Appearance == "" {
			return &s[i].Value
		}
	}
	if v == nil && len(s) > 0 {
		return &s[0].Value
	}
	return v
}

// compose draws an Icon Composer file as one SVG: its layers over its background. Nil for one it cannot read.
func compose(manifest []byte, asset func(name string) []byte) []byte {
	var c composer
	if json.Unmarshal(manifest, &c) != nil {
		return nil
	}
	var defs, body strings.Builder
	n := 0
	paint := func(f *fill) string {
		switch cs := f.colors(); len(cs) {
		case 0:
			return ""
		case 1:
			return cs[0]
		default:
			n++
			fmt.Fprintf(&defs, `<linearGradient id="g%d" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="%s"/><stop offset="1" stop-color="%s"/></linearGradient>`, n, cs[0], cs[len(cs)-1])
			return fmt.Sprintf("url(#g%d)", n)
		}
	}
	bg := paint(usual(c.Fill, c.Fills))
	if bg == "" {
		bg = "#fff"
	}
	drawn := 0
	for i := len(c.Groups) - 1; i >= 0; i-- { // the first is on top
		g := c.Groups[i]
		for j := len(g.Layers) - 1; j >= 0; j-- {
			l := g.Layers[j]
			var one *string
			if l.Image != "" {
				one = &l.Image
			}
			name := usual(one, l.Images)
			if g.Hidden || l.Hidden || name == nil || *name == "" || path.Base(*name) != *name {
				continue
			}
			b := asset(*name)
			ext := strings.ToLower(path.Ext(*name))
			w, h, _ := shape(b, ext)
			if w == 0 || h == 0 {
				return nil
			}
			if ext != ".svg" && max(w, h) > layerSide { // its place is kept, its pixels need not be
				if b, ext = shrink(b, layerSide), ".png"; b == nil {
					return nil
				}
			}
			mime := map[string]string{".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg"}[ext]
			if mime == "" {
				return nil
			}
			at := func(scale float64, move []float64) (s, x, y float64) {
				if scale == 0 {
					scale = 1
				}
				if len(move) == 2 {
					x, y = move[0], move[1]
				}
				return scale, x, y
			}
			s, x, y := at(l.Position.Scale, l.Position.Move)
			gs, gx, gy := at(g.Position.Scale, g.Position.Move)
			s, x, y = s*gs, x*gs+gx, y*gs+gy
			w, h = w*s, h*s
			box := fmt.Sprintf(`x="%g" y="%g" width="%g" height="%g"`, 512+x-w/2, 512+y-h/2, w, h)
			img := fmt.Sprintf(`<image %s href="data:%s;base64,%s"/>`, box, mime, base64.StdEncoding.EncodeToString(b))
			if p := paint(usual(l.Fill, l.Fills)); p != "" {
				n++
				fmt.Fprintf(&defs, `<mask id="m%d" style="mask-type:alpha">%s</mask>`, n, img)
				img = fmt.Sprintf(`<rect %s fill="%s" mask="url(#m%d)"/>`, box, p, n)
			}
			if l.Opacity != nil {
				img = fmt.Sprintf(`<g opacity="%g">%s</g>`, *l.Opacity, img)
			}
			body.WriteString(img)
			drawn++
		}
	}
	if drawn == 0 {
		return nil
	}
	var out bytes.Buffer
	fmt.Fprintf(&out, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1024 1024"><defs>%s</defs><rect width="1024" height="1024" fill="%s"/>%s</svg>`, defs.String(), bg, body.String())
	return out.Bytes()
}

// cssColor reads "srgb:1,0.5,0,1", "display-p3:…" and "extended-gray:0.5,1".
func cssColor(s string) string {
	_, v, ok := strings.Cut(s, ":")
	if !ok {
		return ""
	}
	var n []float64
	for p := range strings.SplitSeq(v, ",") {
		x, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return ""
		}
		n = append(n, min(max(x, 0), 1))
	}
	switch len(n) {
	case 2:
		n = []float64{n[0], n[0], n[0], n[1]}
	case 4:
	default:
		return ""
	}
	return fmt.Sprintf("rgba(%.0f,%.0f,%.0f,%g)", n[0]*255, n[1]*255, n[2]*255, n[3])
}
