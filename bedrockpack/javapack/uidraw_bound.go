package javapack

import (
	"bytes"
	"image"
	"image/draw"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Pictures a binding picks from a folder ('textures/ui/x/' + a name: Cobblemon's 1,000 Pokémon
// icons) are drawn at the sizes the folder's controls have. Cutting each into line bands at each
// size was 230,000 glyphs; instead each is one glyph of the folder's biggest size, and fonts of
// the smaller sizes draw the same sheets with a smaller height (the client scales a bitmap
// glyph to its provider's height), so the sizes cost font providers, not pictures.

// boundRef is a picture's glyph in its folder's fonts.
type boundRef struct {
	Group int  // the folder group (boundFont)
	R     rune // its glyph
	Adv   int  // its advance at the group's size, GUI pixels
	W, H  int  // the picture in its cell at the group's size (Fit groups)
}

// boundGroup is a folder's pictures: their glyph size and the sizes they are drawn at.
type boundGroup struct {
	Size  int   // the glyphs' size (the biggest drawn)
	Sizes []int // the sizes drawn, each at every lift
	Span  int   // its glyphs are the runes from 0xE000, this many
	Fit   bool  // drawn at the biggest size whose picture (not cell) fits the box: paths outside textures/
}

// glyph is the font and the character that draw glyph r of group g at size s and lift k. A
// provider has one height and ascent, so the group's sizes and lifts share fonts, their glyphs
// at code points of their own in the private use planes.
func (gr *boundGroup) glyph(g, s, k int, r rune) (string, rune) {
	slot := max(0, slices.Index(gr.Sizes, s))*len(iconLifts) + max(0, slices.Index(iconLifts, k))
	per, plane := planeSlots(gr.Span, len(gr.Sizes)*len(iconLifts))
	font := Namespace + ":bound" + strconv.Itoa(g) + "_" + strconv.Itoa(slot/per)
	slot %= per
	return font, planeRune(slot, plane, gr.Span) + r - 0xE000
}

// boundPictures makes the glyphs and fonts of the pictures bindings pick from folders.
func (b *builder) boundPictures(lib *uiLib, dirs map[string]map[[2]int]bool, at *DrawAtlas) {
	type provider struct {
		Type   string   `json:"type"`
		File   string   `json:"file"`
		Height int      `json:"height"`
		Ascent int      `json:"ascent"`
		Chars  []string `json:"chars"`
	}
	names := make([]string, 0, len(dirs))
	for d := range dirs {
		names = append(names, d)
	}
	sort.Strings(names)
	// The button pictures last: a picture a folder's binding picks is made at that folder's sizes.
	if len(names) > 0 && names[0] == boundButtonDir {
		names = append(names[1:], boundButtonDir)
	}
	keys := make([]string, 0, len(lib.textures))
	for k := range lib.textures {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, dir := range names {
		sizes := map[int]bool{}
		big := 0
		// Paths outside textures/ (Pokédrock's screens: backgrounds of 446 x 223 and 2,400
		// sprites): the size across the box's longer side, up to 256, a picture fitted into it.
		fit := !strings.HasPrefix(dir, "textures/")
		for sz := range dirs[dir] {
			s := sz[1]
			if sz[0] > 0 {
				s = min(sz[0], sz[1])
				if fit {
					s = max(sz[0], sz[1])
				}
			}
			if fit && s > 64 && boundCount(lib, keys, dir) > boundBigMost {
				s = min(s, 256)
				for _, l := range boundBigSizes {
					if l <= s {
						sizes[l] = true
						big = max(big, l)
					}
				}
				continue
			}
			if s >= 4 && s <= 64 {
				// A short list of sizes: each one is a set of fonts, and every font holds its own
				// copy of the sheets in the client's memory.
				s = boundLadder(s)
				sizes[s] = true
				big = max(big, s)
			}
		}
		if big == 0 {
			continue
		}
		if fit && big > 64 {
			big = 64 // many pictures (sprites): glyphs of 64, drawn bigger by their fonts
		}
		g := len(at.boundGroups)
		group := boundGroup{Size: big, Fit: fit}
		for s := range sizes {
			group.Sizes = append(group.Sizes, s)
		}
		sort.Ints(group.Sizes)
		var sheets []provider
		// Small pictures (item icons) are kept in cells of their own size: the client scales a
		// glyph to its font's height, and every font holds a copy of the sheets.
		type cellSheet struct {
			img  *image.NRGBA
			rows [][]rune
		}
		open := map[int]*cellSheet{}
		next := rune(0xE000)
		flush := func(cell int) {
			cs := open[cell]
			if cs == nil {
				return
			}
			delete(open, cell)
			rows := cs.rows
			used := cs.img.SubImage(image.Rect(0, 0, sheetCols*cell, len(rows)*cell))
			var buf bytes.Buffer
			if encodePNG(&buf, used) == nil {
				name := "font/bound" + strconv.Itoa(g) + "_" + strconv.Itoa(len(sheets))
				b.files["assets/"+Namespace+"/textures/"+name+".png"] = buf.Bytes()
				p := provider{Type: "bitmap", File: Namespace + ":" + name + ".png"}
				for _, r := range rows {
					for len(r) < sheetCols {
						r = append(r, 0)
					}
					p.Chars = append(p.Chars, string(r))
				}
				sheets = append(sheets, p)
			}
		}
		for _, key := range keys {
			t := lib.textures[key]
			if !boundMatch(key, dir) || t.isNine || t.game {
				continue
			}
			if _, done := at.bound[key]; done {
				continue
			}
			img := t.decode()
			if img == nil {
				continue
			}
			// Fitted into a big x big cell, its bottom on the cell's bottom, centred across.
			sw, sh := img.Bounds().Dx(), img.Bounds().Dy()
			fitted := func(c int) (int, int) {
				if sw > sh {
					return c, max(1, c*sh/sw)
				}
				return max(1, c*sw/sh), c
			}
			c := big
			for _, small := range []int{32, 16} {
				if small < c && max(sw, sh) <= small {
					c = small
				}
			}
			w, h := fitted(c)
			pic := resize(img, w, h)
			cs := open[c]
			if cs == nil {
				cs = &cellSheet{img: image.NewNRGBA(image.Rect(0, 0, sheetCols*c, sheetRows*c))}
				open[c] = cs
			}
			if len(cs.rows) == 0 || len(cs.rows[len(cs.rows)-1]) == sheetCols {
				cs.rows = append(cs.rows, nil)
			}
			row := len(cs.rows) - 1
			at0 := image.Pt(len(cs.rows[row])*c+(c-w)/2, row*c+c-h)
			draw.Draw(cs.img, image.Rectangle{Min: at0, Max: at0.Add(image.Pt(w, h))}, pic, image.Point{}, draw.Src)
			cs.rows[row] = append(cs.rows[row], next)
			adv := ((c-w)/2+opaqueWidth(pic))*big/c + 1
			w, h = fitted(big)
			if at.bound == nil {
				at.bound = map[string]boundRef{}
			}
			at.bound[key] = boundRef{Group: g, R: next, Adv: adv, W: w, H: h}
			next++
			if next == 0xF900 {
				break // a font's private use area is full
			}
			if len(cs.rows) == sheetRows && len(cs.rows[row]) == sheetCols {
				flush(c)
			}
		}
		for _, c := range []int{16, 32, big} {
			flush(c)
		}
		if len(sheets) == 0 {
			continue
		}
		group.Span = int(next - 0xE000)
		at.boundGroups = append(at.boundGroups, group)
		fonts := map[string][]provider{}
		for _, s := range group.Sizes {
			for _, k := range iconLifts {
				for _, p := range sheets {
					p.Height, p.Ascent = s, s-iconCell+iconAscent+k
					font := ""
					chars := make([]string, len(p.Chars))
					for i, row := range p.Chars {
						chars[i] = strings.Map(func(r rune) rune {
							if r != 0 {
								font, r = group.glyph(g, s, k, r)
							}
							return r
						}, row)
					}
					p.Chars = chars
					fonts[font] = append(fonts[font], p)
				}
			}
		}
		for font, ps := range fonts {
			b.json("assets/"+Namespace+"/font/"+strings.TrimPrefix(font, Namespace+":")+".json", map[string]any{"providers": ps})
		}
	}
}

// boundEmit draws a picture of a bound folder with its glyph at the size of its box (the
// group's nearest), placed as iconEmit places the game's own.
func (a *DrawAtlas) boundEmit(im DrawImage, order int) *uiEmit {
	ref, ok := a.bound[im.Tex]
	if !ok || ref.Group >= len(a.boundGroups) {
		return nil
	}
	gr := a.boundGroups[ref.Group]
	fit := min(im.W, im.H)
	size := gr.Sizes[0]
	for _, s := range gr.Sizes {
		if gr.Fit {
			// The picture at this size (its cell's bottom, centred across) inside the box.
			if s == gr.Sizes[0] || ref.W*s <= im.W*gr.Size && ref.H*s <= im.H*gr.Size {
				size = s
			}
		} else if s <= fit || s == gr.Sizes[0] {
			size = s // the biggest that fits the box
		}
	}
	if !gr.Fit && size < fit*2/3 {
		// A box much bigger than the group's biggest glyph (a screen's frame picked by a
		// binding, Cobblemon's Pokédex in its colour): drawn as the picture at its own size
		// instead, asked for by the form (PicWants) and made with the next conversion.
		return nil
	}
	// The picture at this size: its cell centred across, the picture on the cell's bottom. The
	// lift whose picture lands nearest the one that centres it in its box.
	w, h := size, size
	if gr.Size > 0 && ref.W > 0 && ref.H > 0 {
		w, h = ref.W*size/gr.Size, ref.H*size/gr.Size
	}
	top2 := 2*im.Y + im.H + h - 2*size // twice the cell's top
	best, lift, line := 1<<30, iconLifts[0], 0
	for _, k := range iconLifts {
		l := max(0, (top2+2*(size+k-11)+uiRow)/(2*uiRow))
		if e := abs(2*(l*uiRow+11-size-k) - top2); e < best {
			best, lift, line = e, k, l
		}
	}
	if best > 1 || abs(w-im.W) > 1 || abs(h-im.H) > 1 {
		a.wantPic(im) // cut at this size and place with the next conversion
	}
	adv := int(0.5+float64(ref.Adv-1)*float64(size)/float64(gr.Size)) + 1
	font, r := gr.glyph(ref.Group, size, lift, ref.R)
	return &uiEmit{x: centred(im.at[0], im.at[2], im.X, im.W, size), row: line, bottom: line + 1, line: line, dy: -(size + lift - 11), h: size, order: order,
		text: string(r), advance: adv, color: 0xFFFFFF, font: font}
}

// boundSizes are the sizes bound folder pictures are drawn at: a box gets the biggest that fits.
var boundSizes = []int{12, 16, 24, 32, 48, 64}

// boundBigSizes are the sizes above 64 a Fit group of more than boundBigMost pictures (sprites)
// is drawn at: glyphs of 64, drawn bigger by their fonts. A smaller group's pictures drawn bigger
// than 64 (screen backgrounds) are cut into line bands as the screens' own pictures are
// (bigBoundWants), so the text over them stays on top.
var boundBigSizes = []int{96, 128, 192, 256}

const boundBigMost = 128

func boundLadder(s int) int {
	out := boundSizes[0]
	for _, l := range boundSizes {
		if l <= s {
			out = l
		}
	}
	return out
}

// boundCount is the number of pictures a binding of dir picks from.
func boundCount(lib *uiLib, keys []string, dir string) int {
	n := 0
	for _, key := range keys {
		if t := lib.textures[key]; boundMatch(key, dir) && !t.isNine && !t.game {
			n++
		}
	}
	return n
}
