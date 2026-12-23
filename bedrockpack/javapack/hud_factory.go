package javapack

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"hash/fnv"
	"image"
	"image/draw"
	"image/png"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/ezchr/delta/bedrockpack/jsonui"
)

// The parts of a pack's HUD the client makes when a text arrives: the title, the action bar and
// the tip each have a factory in the HUD, and a pack that rewrites the control one makes draws its
// own box there (a sidebar sent as a title, a panel sent as the action bar). They are elements of
// the overlay like the controls that are always there; Draws lists the texts the overlay shows
// whole, which are then not shown as Java's own.

// HudTip is the text of a tip message (HudTitle, HudSubtitle and HudActionbar are the others).
const HudTip = "tip"

// hudFactoryLines is the most lines of a label a text's factory makes.
const hudFactoryLines = 20

type hudFactory struct{ kind, global, factory, id, variable string }

var hudFactories = []hudFactory{
	{HudTitle, "#hud_title_text_string", "hud_title_text_factory", "hud_title_text", "$title_text"},
	{HudActionbar, "#hud_actionbar_text_string", "hud_actionbar_text_factory", "hud_actionbar_text", "$actionbar_text"},
	{HudTip, "#tip_text", "hud_tip_text_factory", "hud_tip_text", ""},
}

// HudGlobal is the binding a text of this kind is read from.
func HudGlobal(kind string) string {
	for _, f := range hudFactories {
		if f.kind == kind {
			return f.global
		}
	}
	return ""
}

// inHudFactory is the kind of text whose factory made the control at path, "" none.
func inHudFactory(path string) string {
	for _, f := range hudFactories {
		if strings.Contains(path, "factory:"+f.factory+":") {
			return f.kind
		}
	}
	return ""
}

// factoryGlobals are the layout helper's globals and factories for the server's texts.
func factoryGlobals(g HudGlobals) (map[string]any, map[string]any) {
	vals := perlinHudGlobals(g["#hud_title_text_string"], g["#hud_subtitle_text_string"], g["#hud_actionbar_text_string"])
	vals["#tip_text"] = g["#tip_text"]
	made := map[string]any{}
	for _, f := range hudFactories {
		t := g[f.global]
		if t == "" {
			continue
		}
		vars := map[string]any{}
		if f.variable != "" {
			vars[f.variable] = t
		}
		made[f.factory] = []any{map[string]any{"id": f.id, "vars": vars}}
	}
	return vals, made
}

// hudFactoryElems adds the controls the packs' factories make: laid out with the texts the server
// was seen to send (hudSeen), so that a box as wide as its text is about right.
func (b *builder) hudFactoryElems(ui *hudUI, lib *uiLib) {
	ui.ov.ID = hudID(b.in.Packs)
	ui.ov.Samples = b.hudSeen(ui.ov.ID)
	// The tip apart: it fades out from the start, the others are there when the HUD has settled.
	b.hudKindElems(ui, lib, hudSettle, HudTitle, HudActionbar)
	b.hudKindElems(ui, lib, hudTipAt, HudTip)
}

// hudTipAt is when (seconds) a tip is read: before the game's fade-out has taken much of it.
const hudTipAt = 0.1

func (b *builder) hudKindElems(ui *hudUI, lib *uiLib, at float64, kinds ...string) {
	game := b.in.GameUI
	g := HudGlobals{}
	for _, f := range hudFactories {
		if !slices.Contains(kinds, f.kind) {
			continue
		}
		if g[f.global] = ui.ov.Samples[f.kind]; g[f.global] == "" {
			g[f.global] = "Text"
		}
	}
	type laid struct {
		root *jsonui.Control
		info perlinHudInfo
	}
	lay := func(lib *uiLib, all bool, w, h, at float64) (laid, bool) {
		vals, made := factoryGlobals(g)
		root, info, ok := lib.perlinHudAt(vals, made, all, w, h, at)
		return laid{root, info}, ok
	}
	one, ok1 := lay(lib, true, hudLayoutW1, hudLayoutH1, at)
	two, ok2 := lay(lib, true, hudLayoutW2, hudLayoutH2, at)
	vanillaHud, ok3 := lay(loadUILibOn(game, nil), true, hudLayoutW1, hudLayoutH1, at)
	later, ok4 := lay(lib, false, hudLayoutW1, hudLayoutH1, hudLater)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return
	}
	vanilla := map[string]bool{}
	_, keys := hudKeyed(vanillaHud.root)
	for _, k := range keys {
		vanilla[k] = true
	}
	at2 := map[string]*jsonui.Control{}
	cs2, keys2 := hudKeyed(two.root)
	for i, c := range cs2 {
		at2[keys2[i]] = c
	}
	own := map[*jsonui.Control]string{}
	rect1, rect2 := map[*jsonui.Control][4]float64{}, map[*jsonui.Control][4]float64{}
	labels, kept := map[string]bool{}, map[string]bool{}
	cs, keys := hudKeyed(one.root)
	for i, c := range cs {
		kind := inHudFactory(one.info.paths[c])
		if kind == "" || !hudDraws(c) {
			continue
		}
		if vanilla[keys[i]] {
			if c.Type == "label" {
				kept[kind] = true // the game's own text is still there
			}
			continue
		}
		c2 := at2[keys[i]]
		if c2 == nil || c.Type == "image" && (c.Rect[2] < 0.5 || c.Rect[3] < 0.5) {
			continue
		}
		own[c], rect1[c], rect2[c] = keys[i], c.Rect, c2.Rect
		if c.Type == "label" {
			labels[kind] = true
		}
	}
	if len(own) == 0 {
		return
	}
	stays := map[string]bool{}
	later.root.Walk(func(c *jsonui.Control) {
		if hudDraws(c) && jsonui.EffAlpha(c) > 0 {
			stays[inHudFactory(later.info.paths[c])] = true
		}
	})
	for _, f := range hudFactories {
		if slices.Contains(kinds, f.kind) && labels[f.kind] && !kept[f.kind] {
			ui.ov.Draws = append(ui.ov.Draws, f.kind)
			if !stays[f.kind] {
				ui.ov.Fades = append(ui.ov.Fades, f.kind)
			}
		}
	}
	ui.lines = hudFactoryLines
	ui.engineElems(cs, own, rect1, rect2)
	ui.lines = 0
}

// hudLater is when (seconds) a text the client takes away again is gone.
const hudLater = 30

// DrawsText reports whether the overlay shows the server's texts of this kind whole, and whether
// the client takes one away after its time.
func (o *HudOverlay) DrawsText(kind string) (draws, fades bool) {
	return slices.Contains(o.Draws, kind), slices.Contains(o.Fades, kind)
}

// hudID tells the packs' HUDs apart.
func hudID(packs []*Source) string {
	h := fnv.New64a()
	for _, p := range packs {
		if data, ok := p.File("ui/hud_screen.json"); ok {
			h.Write(data)
		}
	}
	return strconv.FormatUint(h.Sum64(), 36)
}

// hudSeen are the texts of each kind servers were seen to send for this HUD (Input.PicWants).
func (b *builder) hudSeen(id string) map[string]string {
	out := map[string]string{}
	for _, w := range b.in.PicWants {
		p := strings.Split(w, "|")
		if len(p) != 4 || p[0] != "hud" || p[1] != id || out[p[2]] != "" {
			continue
		}
		if t, err := base64.StdEncoding.DecodeString(p[3]); err == nil {
			out[p[2]] = string(t)
		}
	}
	return out
}

// hudWants is what drawing the overlay showed the pack to be without.
type hudWants struct {
	mu   sync.Mutex
	seen map[string]bool
	list []string
}

func (o *HudOverlay) want(key, w string) {
	if o.wants == nil {
		return
	}
	o.wants.mu.Lock()
	defer o.wants.mu.Unlock()
	if o.wants.seen[key] {
		return
	}
	if o.wants.seen == nil {
		o.wants.seen = map[string]bool{}
	}
	o.wants.seen[key] = true
	o.wants.list = append(o.wants.list, w)
}

// Wants takes what the next conversion makes the overlay better with (for Input.PicWants): a text
// of each kind, to lay its box out with, and the packs' own characters that texts used.
func (o *HudOverlay) Wants() []string {
	if o.wants == nil {
		return nil
	}
	o.wants.mu.Lock()
	defer o.wants.mu.Unlock()
	l := o.wants.list
	o.wants.list = nil
	return l
}

// wantTexts notes the texts g has of the kinds that were laid out without one.
func (o *HudOverlay) wantTexts(g HudGlobals) {
	for _, f := range hudFactories {
		if t := g[f.global]; t != "" && o.Samples[f.kind] == "" && slices.Contains(o.Draws, f.kind) {
			o.want("hud|"+f.kind, "hud|"+o.ID+"|"+f.kind+"|"+base64.StdEncoding.EncodeToString([]byte(t)))
		}
	}
}

func privateRune(r rune) bool { return r >= 0xE000 && r <= 0xF8FF }

// hudGlyphs makes the pictures of the packs' own characters the overlay's texts were seen to use:
// each at its size on Bedrock (a cell pixel is a GUI pixel), its ink moved to the left edge as
// Bedrock draws it. The whole sheets would be in memory once for each line of each label.
func (ui *hudUI) hudGlyphs() {
	b := ui.b
	want := map[rune]bool{}
	for _, w := range b.in.PicWants {
		if h, ok := strings.CutPrefix(w, "hudchar|"); ok {
			if n, err := strconv.ParseUint(h, 16, 32); err == nil {
				want[rune(n)] = true
			}
		}
	}
	for _, t := range ui.ov.Samples {
		for _, r := range t {
			if privateRune(r) {
				want[r] = true
			}
		}
	}
	rs := make([]rune, 0, len(want))
	for r := range want {
		rs = append(rs, r)
	}
	slices.Sort(rs)
	ui.ov.Glyphs = map[rune]int{}
	pages := map[rune]*image.NRGBA{}
	bySize := map[[2]int][]rune{}
	cells := map[rune]*image.NRGBA{}
	for _, r := range rs {
		page := r >> 8
		img, ok := pages[page]
		if !ok {
			for _, name := range []string{fmt.Sprintf("font/glyph_%02x", page), fmt.Sprintf("font/glyph_%02X", page)} {
				if data, tga, found := b.findTextureIn("", name); found && !tga && img == nil {
					if m, err := png.Decode(bytes.NewReader(data)); err == nil {
						img = toNRGBA(m)
					}
				}
			}
			pages[page] = img
		}
		ui.ov.Glyphs[r] = 0
		if img == nil {
			continue
		}
		cw, ch := img.Bounds().Dx()/16, img.Bounds().Dy()/16
		if cw < 1 || ch < 1 || cw > 64 || ch > 64 {
			continue
		}
		at := image.Rect(0, 0, cw, ch).Add(image.Pt(int(r&15)*cw, int(r>>4&15)*ch))
		w := inkWidth(img, at)
		left := 0
		for left < w && inkWidth(img, image.Rect(at.Min.X+left, at.Min.Y, at.Min.X+left+1, at.Max.Y)) == 0 {
			left++
		}
		if w == 0 {
			continue
		}
		cell := image.NewNRGBA(image.Rect(0, 0, cw, ch))
		draw.Draw(cell, cell.Bounds(), img, at.Min.Add(image.Pt(left, 0)), draw.Src)
		for y := range ch { // what the next cell brought in
			for x := w - left; x < cw; x++ {
				cell.Pix[cell.PixOffset(x, y)+3] = 0
			}
		}
		cells[r] = cell
		ui.ov.Glyphs[r] = w - left + 1
		bySize[[2]int{cw, ch}] = append(bySize[[2]int{cw, ch}], r)
	}
	var sizes [][2]int
	for s := range bySize {
		sizes = append(sizes, s)
	}
	slices.SortFunc(sizes, func(a, b [2]int) int { return (a[0]-b[0])*1000 + a[1] - b[1] })
	for _, s := range sizes {
		list := bySize[s]
		cols := min(16, len(list))
		rows := (len(list) + cols - 1) / cols
		sheet := image.NewNRGBA(image.Rect(0, 0, cols*s[0], rows*s[1]))
		chars := make([][]rune, rows)
		for i := range chars {
			chars[i] = make([]rune, cols)
		}
		for i, r := range list {
			draw.Draw(sheet, image.Rect(i%cols*s[0], i/cols*s[1], (i%cols+1)*s[0], (i/cols+1)*s[1]), cells[r], image.Point{}, draw.Src)
			chars[i/cols][i%cols] = r
		}
		var buf bytes.Buffer
		if png.Encode(&buf, sheet) != nil {
			continue
		}
		name := fmt.Sprintf("hud/chars_%dx%d.png", s[0], s[1])
		b.files["assets/"+Namespace+"/textures/"+name] = buf.Bytes()
		p := hudGlyphSheet{file: Namespace + ":" + name, h: s[1]}
		for _, c := range chars {
			p.rows = append(p.rows, string(c))
		}
		ui.sheets = append(ui.sheets, p)
	}
}

type hudGlyphSheet struct {
	file string
	h    int
	rows []string
}

// lineFont is a line font of an overlay's label, its line's top at 7 - ascent.
func (ui *hudUI) lineFont(ascent int, chars []string, thin bool) []any {
	provs := []any{map[string]any{"type": "space", "advances": map[string]int{" ": 4}}}
	for _, s := range ui.sheets {
		provs = append(provs, map[string]any{"type": "bitmap", "file": s.file, "height": s.h, "ascent": ascent + (s.h-8)/2, "chars": s.rows})
	}
	if f := faceOf(withFace(0, ui.b.lib().letters)); f != nil {
		provs = append(provs, map[string]any{"type": "bitmap", "file": Namespace + ":font/letters.png", "height": 8, "ascent": ascent, "chars": f.rows})
	}
	if thin {
		provs = append(provs, map[string]any{"type": "bitmap", "file": Namespace + ":hud/thin.png", "height": 8, "ascent": ascent, "chars": thinRows()})
	}
	return append(provs, map[string]any{"type": "bitmap", "file": "minecraft:font/ascii.png", "ascent": ascent, "chars": chars})
}

// line is a line of a label as pieces, and its width: the packs' own characters are pictures,
// untinted. A colour does not end bold text, as on Bedrock.
func (o *HudOverlay) line(s string, e HudElem, thin bool) ([]HudPiece, int) {
	if thin && !e.Thin {
		o.want("hudthin|"+e.Path, "hudthin|"+e.Path)
		thin = false
	}
	var out []HudPiece
	var b strings.Builder
	w := 0
	col, style := "", ""
	bold, code := false, false
	flush := func() {
		if b.Len() > 0 {
			out = append(out, HudPiece{Text: b.String(), Color: e.Color, NoShadow: !e.Shadow})
			b.Reset()
		}
	}
	put := func(r rune) {
		if b.Len() == 0 {
			if thin { // bold letters of its own (thinRune)
				b.WriteString(col + strings.NewReplacer("§l", "", "§L", "").Replace(style))
			} else {
				b.WriteString(col + style)
			}
		}
		b.WriteRune(r)
	}
	for _, r := range s {
		if code {
			code = false
			if j, ok := bedrockCodes[r]; ok {
				r = j
			}
			switch {
			case r == 'r' || r == 'R':
				col, style, bold = "", "", false
			case r == 'l' || r == 'L' || r == 'o' || r == 'O' || r == 'k' || r == 'K':
				if r == 'l' || r == 'L' {
					bold = true
				}
				style += "§" + string(r)
			case strings.ContainsRune("0123456789abcdefABCDEF", r):
				col = "§" + string(r)
			default:
				continue
			}
			flush()
			continue
		}
		if r == '§' {
			code = true
			continue
		}
		if privateRune(r) {
			a, ok := o.Glyphs[r]
			if !ok {
				o.want("hudchar|"+string(r), "hudchar|"+strconv.FormatInt(int64(r), 16))
			}
			if a > 0 {
				flush()
				out = append(out, HudPiece{Text: string(r), Color: "#FFFFFF", NoShadow: true})
				w += a
			}
			continue
		}
		if thin && r != ' ' {
			t := thinRune(r, bold)
			put(t)
			w += thinAdvances()[t]
			continue
		}
		a, ok := o.Letters[r]
		if !ok {
			if a, ok = hudAdvance[r]; !ok {
				r = '?'
				if a, ok = o.Letters[r]; !ok {
					a = hudAdvance[r]
				}
			}
		}
		if bold && !thin {
			a++
		}
		put(r)
		w += a
	}
	flush()
	return out, w
}

// slots are the line slots a label uses: from the slot of its first line when all its lines are
// shown, to that of its last.
func (e *HudElem) slots() (lo, hi int) {
	step := float64(hudLineHeight / hudLineSlot)
	lo = -int(math.Ceil(e.VFrac * float64(e.Lines) * step))
	return lo, max(0, lo+(e.Lines-1)*int(step))
}
