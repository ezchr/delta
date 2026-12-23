package javapack

import (
	"fmt"
	"image"
	"strconv"
	"strings"
)

// Pictures the rest of the atlas cannot tell from a texture and a size: a frame of an animated
// button picture, a nine-slice with a drawing in its middle, a character of a pack's glyph sheets,
// and text in the game's title font.

// framePart is the part of its texture the sprite shows, as a "u" step (x, y, width, height), ""
// when it shows the whole texture. The conversion gives the packs' strips that part (frameVariants).
func (b *uiBuild) framePart(n *uiInst) string {
	if n.ctl == nil {
		return ""
	}
	w, h, ok := numPair(b.propOrBound(n, "uv_size"))
	if !ok || w < 1 || h < 1 {
		return ""
	}
	u, v, _ := numPair(b.propOrBound(n, "uv"))
	return fmt.Sprintf("u%d,%d,%d,%d", int(u), int(v), int(w), int(h))
}

// Small parts fit nearly any texture, and a pack may have thousands: those wait for a form that
// names the picture (Input.PicWants).
const (
	frameMin  = 32
	framesMax = 64
)

// frameVariants makes the parts seen of a button's picture into variants of the packs' textures
// that are strips of frames of that size, and adds them to seen at the sizes they were drawn at.
func frameVariants(lib *uiLib, seen map[string]map[[2]int]bool) map[string]bool {
	out := map[string]bool{}
	for k, sizes := range seen {
		part, ok := strings.CutPrefix(k, seenPic+"#u")
		if !ok {
			continue
		}
		var v [4]int
		f := strings.Split(part, ",")
		for i := range v {
			if i < len(f) {
				v[i], _ = strconv.Atoi(f[i])
			}
		}
		u0, v0, w, h := v[0], v[1], v[2], v[3]
		if w < frameMin || h < frameMin || u0 < 0 || v0 < 0 {
			continue
		}
		var keys []string
		for key, t := range lib.textures {
			if t.game || t.isNine || strings.Contains(key, "#") {
				continue
			}
			iw, ih, ok := (engineTextures{lib}).Size(key)
			if ok && (iw > w || ih > h) && iw%w == 0 && ih%h == 0 && u0+w <= iw && v0+h <= ih {
				keys = append(keys, variantKey(key, fmt.Sprintf("c%d,%d,%d,%d", u0, v0, u0+w, v0+h)))
			}
		}
		if len(keys) > framesMax {
			continue
		}
		for _, key := range keys {
			out[key] = true
			if seen[key] == nil {
				seen[key] = map[[2]int]bool{}
			}
			for sz := range sizes {
				seen[key][sz] = true
			}
		}
	}
	return out
}

// nineVaried reports whether a nine-slice's middle is more than a stretched row and column: its
// columns or its rows differ.
func nineVaried(img *image.NRGBA, nine [4]int) bool {
	sw, sh := img.Bounds().Dx(), img.Bounds().Dy()
	l, t, r, b := nine[0], nine[1], nine[2], nine[3]
	if l+r >= sw || t+b >= sh {
		return false
	}
	for y := 0; y < sh; y++ {
		for x := l + 1; x < sw-r; x++ {
			if img.NRGBAAt(x, y) != img.NRGBAAt(l, y) {
				return true
			}
		}
	}
	for x := 0; x < sw; x++ {
		for y := t + 1; y < sh-b; y++ {
			if img.NRGBAAt(x, y) != img.NRGBAAt(x, t) {
				return true
			}
		}
	}
	return false
}

// nineResize draws a nine-slice w x h: its corners as they are, its edges and middle stretched.
// nil when its borders do not fit.
func nineResize(img *image.NRGBA, nine [4]int, w, h int) *image.NRGBA {
	sw, sh := img.Bounds().Dx(), img.Bounds().Dy()
	l, t, r, b := nine[0], nine[1], nine[2], nine[3]
	if w < 1 || h < 1 || w > 1024 || h > 512 || w <= l+r || h <= t+b || l+r >= sw || t+b >= sh {
		return nil
	}
	at := func(d, size, src, a, z int) int {
		switch {
		case d < a:
			return d
		case d >= size-z:
			return src - (size - d)
		}
		return a + (d-a)*(src-a-z)/(size-a-z)
	}
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		sy := at(y, h, sh, t, b)
		for x := 0; x < w; x++ {
			out.SetNRGBA(x, y, img.NRGBAAt(at(x, w, sw, l, r), sy))
		}
	}
	return out
}

// tenLines gives lines the look of the game's MinecraftTen font in the text Java has: it has
// capitals only, and is heavy (bold where that still fits the label).
func tenLines(lines []string, width, size int) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		plain, bold := &strings.Builder{}, &strings.Builder{}
		bold.WriteString("§l")
		rs := []rune(line)
		for j := 0; j < len(rs); j++ {
			if rs[j] == '§' && j+1 < len(rs) {
				code := "§" + string(rs[j+1])
				plain.WriteString(code)
				bold.WriteString(code + "§l") // a colour ends the bold
				j++
				continue
			}
			up := strings.ToUpper(string(rs[j]))
			plain.WriteString(up)
			bold.WriteString(up)
		}
		out[i] = plain.String()
		if width < 1 || textWidth(bold.String(), size) <= width+width/8 {
			out[i] = bold.String()
		}
	}
	return out
}

// lineGlyph is a character of a pack's glyph sheets in a line of text, drawn as a picture.
type lineGlyph struct {
	tex     string
	x, w, h int
}

// textHeight is how tall text of size ts is.
func textHeight(ts int) int {
	switch sizeOf(ts) {
	case textSmall:
		return 6
	case textLarge:
		return 12
	}
	return glyphHeight
}

// glyphCell is the picture of a character of the packs' glyph sheets (font/glyph_XX.png), with
// its cell's size.
func (lib *uiLib) glyphCell(r rune) (tex string, w, h int) {
	page := int(r >> 8)
	if page < glyphFirstPage || page > glyphLastPage {
		return "", 0, 0
	}
	key := fmt.Sprintf("font/glyph_%02x", page)
	iw, ih, ok := (engineTextures{lib}).Size(key)
	if !ok || iw < 16 || ih < 16 || iw%16 != 0 || ih%16 != 0 {
		return "", 0, 0
	}
	w, h = iw/16, ih/16
	x, y := int(r&15)*w, int(r>>4&15)*h
	return variantKey(key, fmt.Sprintf("c%d,%d,%d,%d", x, y, x+w, y+h)), w, h
}

// lineGlyphs takes the characters of the packs' glyph sheets out of a line, spaces in their
// place, and says where they are drawn. (The shifted text fonts have the letters only.)
func (lib *uiLib) lineGlyphs(line string, size int) (string, []lineGlyph) {
	private := func(r rune) bool { return r >= glyphFirstPage<<8 && r <= glyphLastPage<<8|0xFF }
	if strings.IndexFunc(line, private) < 0 {
		return line, nil
	}
	var out strings.Builder
	var pics []lineGlyph
	for _, r := range line {
		if !private(r) {
			out.WriteRune(r)
			continue
		}
		tex, cw, ch := lib.glyphCell(r)
		if tex == "" {
			out.WriteRune(r)
			continue
		}
		h := textHeight(size)
		w := max(1, (cw*h+ch/2)/ch)
		at := textWidth(out.String(), size)
		pics = append(pics, lineGlyph{tex: tex, x: at, w: w, h: h})
		for textWidth(out.String(), size) < at+w {
			out.WriteByte(' ')
		}
	}
	return out.String(), pics
}

// sheetGlyphsMax: packs with more characters than this get the ones forms used (Input.PicWants).
const sheetGlyphsMax = 3000

// sheetGlyphs adds the characters of the packs' glyph sheets to seen at the sizes of normal and
// small text.
func (lib *uiLib) sheetGlyphs(seen map[string]map[[2]int]bool) map[string]bool {
	out := map[string]bool{}
	size := map[string][2]int{}
	for page := glyphFirstPage; page <= glyphLastPage; page++ {
		t := lib.textures[fmt.Sprintf("font/glyph_%02x", page)]
		if t == nil || t.game {
			continue
		}
		img := t.decode()
		if img == nil {
			continue
		}
		for i := range 256 {
			tex, w, h := lib.glyphCell(rune(page<<8 | i))
			if tex != "" && cellOpaque(img, i%16*w, i/16*h, w, h) {
				out[tex], size[tex] = true, [2]int{w, h}
			}
		}
	}
	if len(out) > sheetGlyphsMax {
		return nil
	}
	for tex, c := range size {
		if seen[tex] == nil {
			seen[tex] = map[[2]int]bool{}
		}
		for _, ts := range []int{textNormal, textSmall} {
			h := textHeight(ts)
			seen[tex][[2]int{max(1, (c[0]*h+c[1]/2)/c[1]), h}] = true
		}
	}
	return out
}
