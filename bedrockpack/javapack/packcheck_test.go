package javapack

// The check of a converted pack's drawn screens: every picture of every sample form is drawn
// alone, as the Java client draws the pack's fonts, and compared with where the layout put it.
// TestPackCheck runs it on a small pack made here; TestPackCheckLocal on packs of one's own:
//
//	DELTA_CHECK_PACKS  Bedrock packs (folders or zips), a path list (top pack last)
//	DELTA_CHECK_FORMS  the forms: a JSON list of ModalFormRequest forms (formlab's), or a folder
//	                   of <name>/sample.json
//	DELTA_CHECK_GAME   the game's UI data folder (its textures and ui), when the packs need it
//
// Both report the fonts, providers and decoded pictures the client keeps for the pack, and what
// was not converted.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

type checkGlyph struct {
	img     *image.NRGBA // nil: a file of the client's, taken as full
	cell    image.Rectangle
	scale   float64
	ascent  int
	advance float64
	space   bool
}

type checkProvider struct {
	Type, File, ID string
	Height, Ascent int
	Chars          []string
	Advances       map[string]float64
	Filter         map[string]bool
}

// checkPack is a converted pack as the client reads it.
type checkPack struct {
	files  map[string][]byte
	images map[string]*image.NRGBA
	defs   map[string][]checkProvider
	fonts  map[string]map[rune]checkGlyph

	providers, glyphs int
	decoded, distinct int
	client            int            // and of the client's own letter sheets, decoded again for each provider
	bad               []string       // fonts or providers the client would reject
	kinds             map[string]int // decoded bytes by the pictures' names without numbers
}

// clientLetters are the decoded bytes of the client's letter sheets a pack's fonts may name.
var clientLetters = map[string]int{"minecraft:font/ascii.png": 128 * 128 * 4,
	"minecraft:font/nonlatin_european.png": 128 * 536 * 4, "minecraft:font/accented.png": 144 * 900 * 4}

// families counts the pack's fonts by their names up to the first number.
func (c *checkPack) families() string {
	n := map[string]int{}
	for id := range c.defs {
		if i := strings.IndexAny(id, "0123456789"); i >= 0 {
			id = id[:i]
		}
		n[id]++
	}
	var out []string
	for id, k := range n {
		if k > 1 {
			out = append(out, fmt.Sprintf("%s %d", id, k))
		}
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

func readCheckPack(t testing.TB, z []byte) *checkPack {
	c := &checkPack{kinds: map[string]int{}, files: unzipAll(t.(*testing.T), z), images: map[string]*image.NRGBA{}, defs: map[string][]checkProvider{}, fonts: map[string]map[rune]checkGlyph{}}
	seen := map[string]bool{}
	for name, raw := range c.files {
		ns, file, ok := strings.Cut(strings.TrimPrefix(name, "assets/"), "/font/")
		if !strings.HasPrefix(name, "assets/") || !ok || !strings.HasSuffix(file, ".json") {
			continue
		}
		var def struct{ Providers []checkProvider }
		if err := json.Unmarshal(raw, &def); err != nil {
			c.bad = append(c.bad, name+": "+err.Error())
			continue
		}
		c.defs[ns+":"+strings.TrimSuffix(file, ".json")] = def.Providers
		for _, p := range def.Providers {
			if p.Type == "reference" {
				continue
			}
			c.providers++
			if p.Type != "bitmap" {
				continue
			}
			h := p.Height
			if h == 0 {
				h = 8
			}
			if p.Ascent > h {
				c.bad = append(c.bad, fmt.Sprintf("%s: ascent %d above height %d (%s)", name, p.Ascent, h, p.File))
			}
			cols := -1
			for _, row := range p.Chars {
				n := len([]rune(row))
				if cols >= 0 && n != cols {
					c.bad = append(c.bad, name+": rows of different lengths ("+p.File+")")
				}
				cols = n
				for _, r := range row {
					if r != 0 {
						c.glyphs++
					}
				}
			}
			c.client += clientLetters[p.File]
			if im := c.image(p.File); im != nil {
				n := im.Bounds().Dx() * im.Bounds().Dy() * 4
				c.decoded += n
				c.kinds[strings.TrimRight(strings.TrimSuffix(p.File, ".png"), "0123456789_x")] += n
				if !seen[p.File] {
					seen[p.File] = true
					c.distinct += n
				}
			}
		}
	}
	return c
}

func (c *checkPack) image(loc string) *image.NRGBA {
	ns, p, ok := strings.Cut(loc, ":")
	if !ok {
		ns, p = "minecraft", loc
	}
	key := "assets/" + ns + "/textures/" + p
	if im, ok := c.images[key]; ok {
		return im
	}
	var out *image.NRGBA
	if b, ok := c.files[key]; ok {
		if src, err := png.Decode(bytes.NewReader(b)); err == nil {
			out = image.NewNRGBA(image.Rect(0, 0, src.Bounds().Dx(), src.Bounds().Dy()))
			draw.Draw(out, out.Bounds(), src, src.Bounds().Min, draw.Src)
		} else {
			c.bad = append(c.bad, key+": "+err.Error())
		}
	}
	c.images[key] = out
	return out
}

// font is a font's glyphs, the first provider of a character winning, references in place.
func (c *checkPack) font(id string) map[rune]checkGlyph {
	if !strings.Contains(id, ":") {
		id = "minecraft:" + id
	}
	if m, ok := c.fonts[id]; ok {
		return m
	}
	m := map[rune]checkGlyph{}
	c.fonts[id] = m
	for _, p := range c.defs[id] {
		if p.Filter["uniform"] {
			continue
		}
		switch p.Type {
		case "reference":
			for r, g := range c.font(p.ID) {
				if _, ok := m[r]; !ok {
					m[r] = g
				}
			}
		case "space":
			for k, v := range p.Advances {
				r := []rune(k)[0]
				if _, ok := m[r]; !ok {
					m[r] = checkGlyph{space: true, advance: v}
				}
			}
		case "bitmap":
			if len(p.Chars) == 0 {
				continue
			}
			im := c.image(p.File)
			if strings.HasPrefix(p.File, "minecraft:item/") || strings.HasPrefix(p.File, "minecraft:block/") {
				im = nil // the client's art, not the picture's: judged by its cell
			}
			iw, ih := 16, 16
			if im != nil {
				iw, ih = im.Bounds().Dx(), im.Bounds().Dy()
			}
			h := p.Height
			if h == 0 {
				h = 8
			}
			cw, ch := iw/len([]rune(p.Chars[0])), ih/len(p.Chars)
			if cw == 0 || ch == 0 || p.Ascent > h {
				continue
			}
			scale := float64(h) / float64(ch)
			for y, row := range p.Chars {
				for x, r := range []rune(row) {
					if _, ok := m[r]; ok || r == 0 {
						continue
					}
					g := checkGlyph{img: im, cell: image.Rect(x*cw, y*ch, (x+1)*cw, (y+1)*ch), scale: scale, ascent: p.Ascent}
					w := cw
					if im != nil {
						w = opaqueWidth(im.SubImage(g.cell).(*image.NRGBA))
					}
					g.advance = math.Floor(0.5+float64(w)*scale) + 1
					m[r] = g
				}
			}
		}
	}
	return m
}

type box struct{ x0, y0, x1, y1 float64 }

func (b box) union(o box) box {
	if b.x1 <= b.x0 {
		return o
	}
	return box{math.Min(b.x0, o.x0), math.Min(b.y0, o.y0), math.Max(b.x1, o.x1), math.Max(b.y1, o.y1)}
}

// alphaBox is the part of r in img at least half as opaque as thr asks.
func alphaBox(img *image.NRGBA, r image.Rectangle, thr uint8) (image.Rectangle, bool) {
	out := image.Rectangle{}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if img.NRGBAAt(x, y).A >= thr {
				out = out.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return out, !out.Empty()
}

// drawn is the box of what a compiled screen's glyphs draw, and whether any came from a file of
// the client's; missing counts characters their font has no glyph for.
func (c *checkPack) drawn(cp *Compiled, thr uint8) (b box, client bool, missing int) {
	for li, line := range cp.Lines {
		x, top := 0.0, float64(li*uiRow)
		for _, run := range line {
			m := c.font(run.Font)
			for _, r := range run.Text {
				g, ok := m[r]
				if !ok {
					missing++
					x += 6
					continue
				}
				if !g.space {
					y := top + 7 - float64(g.ascent)
					r, ok := g.cell, true
					if g.img == nil {
						client = true
					} else {
						r, ok = alphaBox(g.img, g.cell, thr)
					}
					if ok {
						b = b.union(box{x + float64(r.Min.X-g.cell.Min.X)*g.scale, y + float64(r.Min.Y-g.cell.Min.Y)*g.scale,
							x + float64(r.Max.X-g.cell.Min.X)*g.scale, y + float64(r.Max.Y-g.cell.Min.Y)*g.scale})
					}
				}
				x += g.advance
				if run.Bold {
					x++
				}
			}
		}
	}
	return b, client, missing
}

// laid is the box the screen's layout gave im.
func laid(im DrawImage) box {
	if im.at[2] > 0 && im.at[3] > 0 {
		return box{im.at[0], im.at[1], im.at[0] + im.at[2], im.at[1] + im.at[3]}
	}
	return box{float64(im.X), float64(im.Y), float64(im.X + im.W), float64(im.Y + im.H)}
}

// expected is the box of im's picture where the layout put it (nil texture: all of it).
func expected(lib *uiLib, im DrawImage) (box, uint8) {
	full := laid(im)
	t := lib.textures[im.Tex]
	if t == nil {
		return full, 128
	}
	img := t.decode()
	if img == nil {
		return full, 128
	}
	if t.isNine {
		if r := nineResize(img, t.nine, im.W, im.H); r != nil {
			img = r
		}
	}
	top := uint8(0)
	for i := 3; i < len(img.Pix); i += 4 {
		top = max(top, img.Pix[i])
	}
	thr := uint8((int(top) + 1) / 2)
	if thr == 0 {
		return box{}, 1
	}
	r, ok := alphaBox(img, img.Bounds(), thr)
	if !ok {
		return box{}, thr
	}
	sx, sy := (full.x1-full.x0)/float64(img.Bounds().Dx()), (full.y1-full.y0)/float64(img.Bounds().Dy())
	return box{full.x0 + float64(r.Min.X)*sx, full.y0 + float64(r.Min.Y)*sy, full.x0 + float64(r.Max.X)*sx, full.y0 + float64(r.Max.Y)*sy}, thr
}

type checkCounts struct {
	pictures, good, near, far, size, gone int
	wrong                                 []string
}

func (n *checkCounts) String() string {
	return fmt.Sprintf("%d pictures: %d within half a pixel, %d off by up to 1.5, %d by more, %d at another size, %d not drawn",
		n.pictures, n.good, n.near, n.far, n.size, n.gone)
}

// place draws every picture of dl on its own and counts where it lands.
func (n *checkCounts) place(c *checkPack, a *DrawAtlas, form string, dl *DrawList, done map[DrawImage]bool) {
	lib := a.uiLib()
	for _, im := range dl.Images {
		key := im
		key.Tint, key.at = 0, [4]float64{}
		if done[key] || im.W <= 0 || im.H <= 0 {
			continue
		}
		done[key] = true
		exp, thr := expected(lib, im)
		if exp.x1 <= exp.x0 {
			continue // nothing to see
		}
		one := &DrawList{W: dl.W, H: dl.H, Images: []DrawImage{im}, Ops: []int{0}}
		got, client, missing := c.drawn(a.Compile(one), thr)
		n.pictures++
		if client { // the client's own picture: its box is the cell's
			exp = laid(im)
		}
		at := fmt.Sprintf("%s: %s %d,%d %dx%d drawn %.1f,%.1f %.1fx%.1f, want %.1f,%.1f %.1fx%.1f", form, im.Tex, im.X, im.Y, im.W, im.H,
			got.x0, got.y0, got.x1-got.x0, got.y1-got.y0, exp.x0, exp.y0, exp.x1-exp.x0, exp.y1-exp.y0)
		if got.x1 <= got.x0 || missing > 0 {
			n.gone++
			n.wrong = append(n.wrong, at+" (missing)")
			continue
		}
		const half = 0.5 + 1e-6
		sized := math.Abs((got.x1-got.x0)-(exp.x1-exp.x0)) > 2*half || math.Abs((got.y1-got.y0)-(exp.y1-exp.y0)) > 2*half
		off := max(math.Abs((got.x0+got.x1)-(exp.x0+exp.x1))/2, math.Abs((got.y0+got.y1)-(exp.y0+exp.y1))/2)
		if sized {
			n.size++
		}
		switch {
		case off <= half:
			n.good++
		case off <= 1.5:
			n.near++
		default:
			n.far++
		}
		if sized || off > half {
			n.wrong = append(n.wrong, at)
		}
	}
}

type checkForm struct {
	name, title, body string
	buttons           []FormButtonIn
}

func checkForms(t *testing.T, path string) []checkForm {
	type raw struct {
		Name, Title, Content, Body, Type string
		Buttons, Elements                []struct {
			Type, Text string
			Image      json.RawMessage
		}
	}
	read := func(name string, f raw) checkForm {
		out := checkForm{name: name, title: f.Title, body: f.Content + f.Body}
		list := f.Buttons
		if len(list) == 0 {
			list = f.Elements
		}
		for _, b := range list {
			if b.Type != "" && b.Type != "button" {
				continue
			}
			in := FormButtonIn{Text: b.Text}
			var path string
			var img struct{ Type, Data string }
			if json.Unmarshal(b.Image, &path) == nil {
				in.Image = path
			} else if json.Unmarshal(b.Image, &img) == nil && img.Type == "path" {
				in.Image = img.Data
			}
			out.buttons = append(out.buttons, in)
		}
		return out
	}
	var out []checkForm
	if st, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if st.IsDir() {
		dirs, _ := os.ReadDir(path)
		for _, d := range dirs {
			b, err := os.ReadFile(filepath.Join(path, d.Name(), "sample.json"))
			if err != nil {
				continue
			}
			var f raw
			if json.Unmarshal(b, &f) == nil {
				out = append(out, read(d.Name(), f))
			}
		}
		return out
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var list []raw
	// content is a custom form's element list in some: those are left out.
	var each []json.RawMessage
	if err := json.Unmarshal(b, &each); err != nil {
		t.Fatal(err)
	}
	for i, m := range each {
		var f raw
		if json.Unmarshal(m, &f) != nil {
			continue
		}
		list = append(list, f)
		if f.Name == "" {
			f.Name = fmt.Sprint("form", i)
		}
		out = append(out, read(f.Name, f))
	}
	return out
}

// runPackCheck converts packs twice (the second time with what the forms asked for, as a server's
// next conversion), at both menu sizes, and checks the second one's pictures.
func runPackCheck(t *testing.T, packs []*Source, game *Source, forms []checkForm) {
	for _, menu := range []string{MenuSmall, MenuOriginal} {
		t.Run(menu, func(t *testing.T) {
			in := &Input{Packs: packs, GameUI: game, DrawScreens: true, FormIcons: true, MenuSize: menu}
			start := time.Now()
			res, err := Convert(in)
			if err != nil {
				t.Fatal(err)
			}
			first := time.Since(start)
			if res.Draw == nil {
				t.Skip("no screens of the pack's own")
			}
			lay := func(a *DrawAtlas, f checkForm) (*DrawList, bool) {
				return a.LayoutForm(&DrawData{Title: f.title, Body: f.body, Buttons: f.buttons, Small: menu == MenuSmall})
			}
			for _, f := range forms {
				if dl, ok := lay(res.Draw, f); ok {
					res.Draw.Compile(dl)
				}
			}
			in.PicWants, in.IconWants = res.Draw.PicWants(), res.Draw.Wants()
			start = time.Now()
			if res, err = Convert(in); err != nil {
				t.Fatal(err)
			}
			c := readCheckPack(t, res.Zip)
			t.Logf("converted in %s, again with %d pictures and %d icon sizes asked for in %s",
				first.Round(time.Millisecond), len(in.PicWants), len(in.IconWants), time.Since(start).Round(time.Millisecond))
			t.Logf("pack %d bytes: %d fonts, %d providers, %d glyphs, %.1f MB of pictures decoded (%.1f MB distinct)",
				len(res.Zip), len(c.defs), c.providers, c.glyphs, float64(c.decoded)/(1<<20), float64(c.distinct)/(1<<20))
			var kinds []string
			for k, n := range c.kinds {
				if n >= 1<<20 {
					kinds = append(kinds, fmt.Sprintf("%s %.1f MB", k, float64(n)/(1<<20)))
				}
			}
			sort.Strings(kinds)
			t.Logf("decoded by kind: %s", strings.Join(kinds, ", "))
			t.Logf("fonts by name: %s; %.1f MB more for the client's letter sheets", c.families(), float64(c.client)/(1<<20))
			for _, m := range res.Stats.Missing {
				t.Logf("not converted: %s", m)
			}
			n := &checkCounts{}
			done := map[DrawImage]bool{}
			drawnForms, undrawn := 0, []string{}
			missing := map[string]bool{}
			for _, f := range forms {
				dl, ok := lay(res.Draw, f)
				if !ok {
					undrawn = append(undrawn, f.name)
					continue
				}
				drawnForms++
				cp := res.Draw.Compile(dl)
				for _, m := range append(cp.Missing, dl.Missing...) {
					missing[m] = true
				}
				for li, line := range cp.Lines {
					for _, run := range line {
						for _, r := range run.Text {
							if _, ok := c.font(run.Font)[r]; !ok && r > 0x7f && r >= 0xE000 && r < 0xF900 {
								t.Errorf("%s line %d: %U has no glyph in %s", f.name, li, r, run.Font)
							}
						}
					}
				}
				n.place(c, res.Draw, f.name, dl, done)
			}
			t.Logf("%d forms drawn, not drawn: %v", drawnForms, undrawn)
			var miss []string
			for m := range missing {
				miss = append(miss, m)
			}
			sort.Strings(miss)
			t.Logf("without a picture: %v", miss)
			t.Log(n)
			for _, b := range c.bad {
				t.Error(b)
			}
			if len(n.wrong) > 0 {
				t.Errorf("%d pictures misplaced or missized:\n%s", len(n.wrong), strings.Join(n.wrong[:min(len(n.wrong), 40)], "\n"))
			}
		})
	}
}

func TestPackCheckLocal(t *testing.T) {
	packs, forms := os.Getenv("DELTA_CHECK_PACKS"), os.Getenv("DELTA_CHECK_FORMS")
	if packs == "" || forms == "" {
		t.Skip("DELTA_CHECK_PACKS and DELTA_CHECK_FORMS not set")
	}
	var srcs []*Source
	for _, p := range filepath.SplitList(packs) {
		var src *Source
		var err error
		if st, e := os.Stat(p); e == nil && !st.IsDir() {
			var b []byte
			if b, err = os.ReadFile(p); err == nil {
				src, err = ReadSource(bytes.NewReader(b), int64(len(b)), filepath.Base(p), "1.0.0", "")
			}
		} else {
			src, err = ReadDir(p)
		}
		if err != nil {
			t.Fatal(err)
		}
		srcs = append(srcs, src)
	}
	var game *Source
	if g := os.Getenv("DELTA_CHECK_GAME"); g != "" {
		var err error
		if game, err = ReadDir(g); err != nil {
			t.Fatal(err)
		}
	}
	runPackCheck(t, srcs, game, checkForms(t, forms))
}

// checkScreen puts pictures at odd and fractional places, at their own and at other sizes, over
// a nine-slice frame and each other, and buttons with pictures of the pack's and the game's.
const checkScreen = `{
  "namespace": "server_form",
  "long_form": { "type": "panel", "size": [201, 163], "controls": [
    { "frame": { "type": "image", "texture": "textures/ui/check/frame", "size": ["100%", "100%"] } },
    { "a@server_form.pic": { "size": [10, 10], "offset": [4, 3] } },
    { "b@server_form.pic": { "size": [13, 11], "offset": [19, 4] } },
    { "c@server_form.pic": { "size": [7, 7], "offset": [37, 5] } },
    { "d@server_form.pic": { "size": [20, 20], "offset": [49, 7] } },
    { "e@server_form.pic": { "size": [33, 17], "offset": [74, 8] } },
    { "f@server_form.pic": { "size": [16, 16], "offset": [112, 2] } },
    { "g@server_form.pic": { "size": [16, 16], "offset": [131, 11] } },
    { "h@server_form.big": { "size": [64, 48], "offset": [5, 33] } },
    { "i@server_form.big": { "size": [31, 23], "offset": [75, 35] } },
    { "j@server_form.pic": { "size": ["11.3%", "9.1%"], "offset": ["56.7%", "41.3%"] } },
    { "k@server_form.big": { "size": ["20.2%", "13.7%"], "offset": ["73.9%", "22.6%"] } },
    { "over@server_form.pic": { "size": [12, 12], "offset": [30, 44] } },
    { "line": { "type": "image", "texture": "textures/ui/check/white", "size": [180, 1], "offset": [10, 85], "anchor_from": "top_left", "anchor_to": "top_left" } },
    { "bar": { "type": "image", "texture": "textures/ui/check/white", "size": [50, 7], "offset": [141, 33], "anchor_from": "top_left", "anchor_to": "top_left" } },
    { "n": { "type": "image", "texture": "textures/ui/check/frame", "size": [41, 25], "offset": [145, 45], "anchor_from": "top_left", "anchor_to": "top_left" } },
    { "list": { "type": "stack_panel", "orientation": "vertical", "size": [180, 74], "offset": [9, 88], "anchor_from": "top_left", "anchor_to": "top_left",
        "factory": { "name": "buttons", "control_name": "server_form.button" }, "collection_name": "form_buttons",
        "bindings": [ { "binding_name": "#form_button_length", "binding_name_override": "#collection_length" } ] } }
  ] },
  "pic": { "type": "image", "texture": "textures/ui/check/box", "anchor_from": "top_left", "anchor_to": "top_left" },
  "big": { "type": "image", "texture": "textures/ui/check/big", "anchor_from": "top_left", "anchor_to": "top_left" },
  "button": { "type": "panel", "size": [180, 17], "controls": [
    { "btn": { "type": "button", "size": [180, 17], "default_control": "default", "$pressed_button_name": "button.form_button_click",
        "controls": [ { "default": { "type": "image", "texture": "textures/ui/check/frame" } } ] } },
    { "icon@server_form.icon": { "size": [15, 15], "offset": [3, 1] } },
    { "icon2@server_form.icon": { "size": [11, 11], "offset": [160, 3] } },
    { "text": { "type": "label", "text": "#form_button_text", "offset": [22, 4], "anchor_from": "top_left", "anchor_to": "top_left",
        "bindings": [ { "binding_name": "#form_button_text", "binding_type": "collection", "binding_collection_name": "form_buttons" } ] } }
  ] },
  "icon": { "type": "image", "anchor_from": "top_left", "anchor_to": "top_left", "bindings": [
    { "binding_name": "#form_button_texture", "binding_name_override": "#texture", "binding_type": "collection", "binding_collection_name": "form_buttons" },
    { "binding_name": "#form_button_texture_file_system", "binding_name_override": "#texture_file_system", "binding_type": "collection", "binding_collection_name": "form_buttons" } ] }
}`

// checkSource is the small pack of TestPackCheck.
func checkSource() *Source {
	pic := func(w, h int, f func(x, y int) color.NRGBA) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				img.SetNRGBA(x, y, f(x, y))
			}
		}
		var buf bytes.Buffer
		png.Encode(&buf, img)
		return buf.Bytes()
	}
	edged := func(w, h int, edge, in color.NRGBA) []byte {
		return pic(w, h, func(x, y int) color.NRGBA {
			if x == 0 || y == 0 || x == w-1 || y == h-1 {
				return edge
			}
			return in
		})
	}
	return &Source{UUID: "check", Version: "1.0.0", Name: "check", files: map[string][]byte{
		"ui/server_form.json":          []byte(checkScreen),
		"textures/ui/check/box.png":    edged(10, 10, color.NRGBA{200, 40, 40, 255}, color.NRGBA{240, 200, 60, 255}),
		"textures/ui/check/frame.png":  edged(16, 16, color.NRGBA{90, 90, 110, 255}, color.NRGBA{40, 40, 50, 255}),
		"textures/ui/check/frame.json": []byte(`{"nineslice_size": 3, "base_size": [16, 16]}`),
		"textures/ui/check/white.png":  pic(4, 4, func(x, y int) color.NRGBA { return color.NRGBA{255, 255, 255, 255} }),
		"textures/ui/check/big.png": pic(64, 48, func(x, y int) color.NRGBA {
			return color.NRGBA{uint8(x * 4), uint8(y * 5), uint8((x/8 + y/8) % 2 * 200), 255}
		}),
		"textures/ui/check/gem.png": edged(16, 16, color.NRGBA{20, 160, 90, 255}, color.NRGBA{140, 255, 200, 255}),
	}}
}

func TestPackCheck(t *testing.T) {
	buttons := func(images ...string) []FormButtonIn {
		var out []FormButtonIn
		for i, im := range images {
			out = append(out, FormButtonIn{Text: fmt.Sprint("Button ", i), Image: im})
		}
		return out
	}
	runPackCheck(t, []*Source{checkSource()}, nil, []checkForm{
		{name: "pictures", title: "Pictures", buttons: buttons("textures/ui/check/gem", "textures/items/diamond", "textures/ui/check/box", "")},
		{name: "more", title: "More", buttons: buttons("textures/items/apple", "textures/ui/check/big", "textures/items/diamond_sword", "textures/ui/check/gem")},
		{name: "none", title: "None"},
	})
}
