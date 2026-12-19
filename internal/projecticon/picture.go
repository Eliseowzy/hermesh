package projecticon

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/draw"
	_ "image/jpeg" // image.Decode reads them
	"image/png"
	"regexp"
	"strconv"
)

const (
	side      = 64       // a raster picture's, in pixels: the app shows 28 at most, on a 2x screen
	maxFile   = 3 << 20  // of a file opened
	maxKept   = 64 << 10 // of a picture kept as it is
	maxPixels = 9 << 20  // of a raster decoded (3072x3072)
)

// picture makes what is kept and sent of an image file: a raster as a PNG of
// at most side pixels, an SVG, WebP or old icon as it is. Nil for one that is
// no icon: long and thin, too small, blank, or too large to keep.
func picture(b []byte, ext string) []byte {
	if bytes.HasPrefix(b, []byte("icns")) {
		b = icnsPNG(b)
	}
	w, h, ok := shape(b, ext)
	if !ok || w > 1.5*h || h > 1.5*w {
		return nil
	}
	if bytes.HasPrefix(b, []byte{0, 0, 1, 0}) {
		var m image.Image
		if b, m = icoImage(b); m != nil {
			return small(m, side)
		}
	} else if bytes.HasPrefix(b, []byte("\x89PNG")) || bytes.HasPrefix(b, []byte{0xff, 0xd8}) {
		return shrink(b, side)
	}
	if len(b) == 0 || len(b) > maxKept {
		return nil
	}
	return b
}

// MediaType is what a picture is; "" for none this package makes.
func MediaType(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG")):
		return "image/png"
	case bytes.HasPrefix(b, []byte("RIFF")):
		return "image/webp"
	case bytes.HasPrefix(b, []byte{0, 0, 1, 0}):
		return "image/x-icon"
	case svgTag.Match(b[:min(len(b), 64<<10)]):
		return "image/svg+xml"
	}
	return ""
}

// shrink makes a PNG or JPEG a PNG of at most side pixels, each the average
// of those it stands for; nil for one that is blank or cannot be read.
func shrink(b []byte, side int) []byte {
	c, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || c.Width <= 0 || c.Height <= 0 || c.Width > maxPixels/c.Height {
		return nil
	}
	m, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	return small(m, side)
}

func small(m image.Image, side int) []byte {
	r := m.Bounds()
	in, ok := m.(*image.RGBA)
	if !ok {
		in = image.NewRGBA(r)
		draw.Draw(in, r, m, r.Min, draw.Src)
	}
	long := max(r.Dx(), r.Dy())
	side = min(side, long)
	w, h := max(1, r.Dx()*side/long), max(1, r.Dy()*side/long)
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	var lo, hi [4]uint8
	for i := range lo {
		lo[i] = 255
	}
	for y := range h {
		y0, y1 := y*r.Dy()/h, (y+1)*r.Dy()/h
		for x := range w {
			x0, x1 := x*r.Dx()/w, (x+1)*r.Dx()/w
			var sum [4]uint64
			for j := y0; j < y1; j++ {
				row := in.Pix[j*in.Stride+4*x0 : j*in.Stride+4*x1]
				for i := 0; i+3 < len(row); i += 4 {
					sum[0] += uint64(row[i])
					sum[1] += uint64(row[i+1])
					sum[2] += uint64(row[i+2])
					sum[3] += uint64(row[i+3])
				}
			}
			n := uint64((y1 - y0) * (x1 - x0))
			for i, s := range sum {
				lo[i], hi[i] = min(lo[i], uint8(s/n)), max(hi[i], uint8(s/n))
			}
			if sum[3] > 0 {
				p := out.Pix[out.PixOffset(x, y):]
				for i := range 3 {
					p[i] = uint8(sum[i] * 255 / sum[3])
				}
				p[3] = uint8(sum[3] / n)
			}
		}
	}
	blank := true
	for i := range lo {
		blank = blank && hi[i]-lo[i] < 16
	}
	if blank {
		return nil
	}
	var buf bytes.Buffer
	if png.Encode(&buf, out) != nil {
		return nil
	}
	return buf.Bytes()
}

// icoImage takes one image out of an old icon file, the smallest of at least
// side pixels or else the largest. One it cannot decode (fewer than 32 bits a
// pixel) comes as an icon file of its own, for the app to show.
func icoImage(b []byte) (file []byte, m image.Image) {
	var entry, data []byte
	best := 0
	for i := range int(binary.LittleEndian.Uint16(b[4:])) {
		at := 6 + 16*i
		if at+16 > len(b) {
			break
		}
		e := b[at : at+16]
		w, n, off := int(e[0]), uint64(binary.LittleEndian.Uint32(e[8:])), uint64(binary.LittleEndian.Uint32(e[12:]))
		if w == 0 {
			w = 256
		}
		if off+n <= uint64(len(b)) && (best < side && w > best || w >= side && w < best) {
			entry, data, best = e, b[off:off+n], w
		}
	}
	if bytes.HasPrefix(data, []byte("\x89PNG")) {
		if c, err := png.DecodeConfig(bytes.NewReader(data)); err != nil || c.Width > 1024 || c.Height > 1024 {
			return nil, nil
		}
		m, _ = png.Decode(bytes.NewReader(data))
		return nil, m
	}
	if len(data) < 40 {
		return nil, nil
	}
	// A bitmap without its file header: rows from the bottom up, blue first,
	// then a mask that 32-bit ones do not need.
	head, bits := binary.LittleEndian.Uint32(data), binary.LittleEndian.Uint16(data[14:])
	if pix := data[min(uint64(head), uint64(len(data))):]; bits == 32 && len(pix) >= 4*best*best && binary.LittleEndian.Uint32(data[4:]) == uint32(best) {
		out := image.NewNRGBA(image.Rect(0, 0, best, best))
		for y := range best {
			from, to := pix[4*best*(best-1-y):], out.Pix[y*out.Stride:]
			for x := 0; x < 4*best; x += 4 {
				to[x], to[x+1], to[x+2], to[x+3] = from[x+2], from[x+1], from[x], from[x+3]
			}
		}
		return nil, out
	}
	file = append([]byte{0, 0, 1, 0, 1, 0}, entry...)
	binary.LittleEndian.PutUint32(file[6+12:], 22)
	return append(file, data...), nil
}

var svgTag = regexp.MustCompile(`(?is)<svg\b[^>]*>`)
var viewBox = regexp.MustCompile(`(?i)viewBox\s*=\s*["']\s*[-+\d.e]+[\s,]+[-+\d.e]+[\s,]+([\d.e+]+)[\s,]+([\d.e+]+)`)
var svgW = regexp.MustCompile(`(?i)\swidth\s*=\s*["']\s*([\d.]+)(px|pt|mm|cm|in)?\s*["']`)
var svgH = regexp.MustCompile(`(?i)\sheight\s*=\s*["']\s*([\d.]+)(px|pt|mm|cm|in)?\s*["']`)

// shape reads an image's width and height from its first bytes; false for one that is none, or too small to show.
func shape(b []byte, ext string) (w, h float64, ok bool) {
	switch {
	case ext == ".svg":
		tag := svgTag.Find(b[:min(len(b), 64<<10)])
		if m := viewBox.FindSubmatch(tag); m != nil {
			w, _ = strconv.ParseFloat(string(m[1]), 64)
			h, _ = strconv.ParseFloat(string(m[2]), 64)
		} else if x, y := svgW.FindSubmatch(tag), svgH.FindSubmatch(tag); x != nil && y != nil {
			w, _ = strconv.ParseFloat(string(x[1]), 64)
			h, _ = strconv.ParseFloat(string(y[1]), 64)
		}
		return w, h, w > 0 && h > 0
	case len(b) > 24 && bytes.HasPrefix(b, []byte("\x89PNG")):
		w, h = float64(binary.BigEndian.Uint32(b[16:])), float64(binary.BigEndian.Uint32(b[20:]))
	case len(b) > 22 && bytes.HasPrefix(b, []byte{0, 0, 1, 0}):
		for i := 0; i < int(b[4]) && 6+16*i+16 <= len(b); i++ {
			s := float64(b[6+16*i])
			if s == 0 {
				s = 256
			}
			w = max(w, s)
		}
		h = w
	case len(b) > 30 && bytes.HasPrefix(b, []byte("RIFF")) && string(b[8:12]) == "WEBP":
		switch string(b[12:16]) {
		case "VP8X":
			w, h = float64(int(b[24])|int(b[25])<<8|int(b[26])<<16)+1, float64(int(b[27])|int(b[28])<<8|int(b[29])<<16)+1
		case "VP8 ":
			w, h = float64(binary.LittleEndian.Uint16(b[26:])&0x3fff), float64(binary.LittleEndian.Uint16(b[28:])&0x3fff)
		case "VP8L":
			v := binary.LittleEndian.Uint32(b[21:])
			w, h = float64(v&0x3fff)+1, float64(v>>14&0x3fff)+1
		}
	case bytes.HasPrefix(b, []byte("icns")):
		if p := icnsPNG(b); p != nil {
			return shape(p, ".png")
		}
	case bytes.HasPrefix(b, []byte{0xff, 0xd8}):
		for i := 2; i+9 < len(b) && b[i] == 0xff; i += 2 + int(binary.BigEndian.Uint16(b[i+2:])) {
			if k := b[i+1]; k >= 0xc0 && k <= 0xcf && k != 0xc4 && k != 0xc8 && k != 0xcc {
				h, w = float64(binary.BigEndian.Uint16(b[i+5:])), float64(binary.BigEndian.Uint16(b[i+7:]))
				break
			}
		}
	}
	return w, h, max(w, h) >= 32
}

// icnsPNG is the PNG in an icns file nearest above 128 pixels; nil for a file with old formats only.
func icnsPNG(b []byte) (best []byte) {
	size := 0
	for o := 8; o+8 <= len(b); {
		n := int(binary.BigEndian.Uint32(b[o+4:]))
		if n < 8 || o+n > len(b) {
			break
		}
		if p := b[o+8 : o+n]; len(p) > 24 && bytes.HasPrefix(p, []byte("\x89PNG")) {
			w := int(binary.BigEndian.Uint32(p[16:]))
			if best == nil || size < 128 && w > size || w >= 128 && w < size {
				best, size = p, w
			}
		}
		o += n
	}
	return best
}
