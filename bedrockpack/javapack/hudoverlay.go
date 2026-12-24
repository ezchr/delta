package javapack

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// HUD overlays: the pictures and texts a pack adds to the HUD in ui/hud_screen.json, drawn on
// Java where the pack has them, as BetterHud draws a HUD on Java with no client mod.
//
// Everything is one line of text in the action bar. Each control of the pack's HUD is an element
// with a font of its own: a picture is a glyph of it, a text is written in a copy of Java's ascii
// font. Every font's ascent puts its glyphs far below the screen, element k at k*hudRegion pixels
// under the action bar's line, so the text shader (hudshader.go, which the converted pack replaces)
// knows a glyph of element k by its height, takes it away from there and puts it where the pack
// has the control: at a point of the screen given as a part of the screen's size and pixels
// (anchors, offsets, sizes in % and px), scaled to the control's size. Between the elements the
// line has spaces of negative width (the space font), so that the whole line is 0 wide, starts at
// the middle of the screen and so every glyph's place in the line is known. A text of the server's
// own in the action bar follows the elements, still in the middle.
//
// What the elements show comes from the server: a label bound to the title, the subtitle or the
// action bar text (#hud_title_text_string ...) shows the last one the server sent, through the
// pack's view bindings (a marker cut off, a test that shows or hides a control), which the bridge
// evaluates as Bedrock does (uiexpr.go). What cannot be drawn this way is in HudOverlay.Report.

const (
	// hudRegion is how far apart the elements' glyphs are, in GUI pixels: more than the
	// highest GUI (a 4K screen at GUI scale 1) with room on both sides.
	hudRegion = 16384
	// hudLineSlot is the step of a text line's place: a line's glyphs are in the font of its
	// slot, slot j at j*hudLineSlot pixels from the control's top.
	hudLineSlot = 5
	// hudLineHeight is a text line's height on Bedrock.
	hudLineHeight = 10
	// hudMaxLines is the most lines of one label.
	hudMaxLines = 4
	// hudMaxElems is the most elements of an overlay.
	hudMaxElems = 400
	// hudMaxGlyph is the most pixels a picture's glyph is wide or high (Java's glyph pages are 256).
	hudMaxGlyph = 256
	// HudSpaceFont is the font of the spaces (positive and negative) between the elements.
	HudSpaceFont = Namespace + ":hud/space"
	hudSpaceBits = 15
)

// HudOverlay is a pack's HUD as the bridge draws it.
type HudOverlay struct {
	// Engine: built on the JSON UI engine; what the elements show is HudView.Overlay's.
	Engine bool
	// Perlin: built on the layout helper's HUD; its element keys are the helper's.
	Perlin bool
	eng    *HudView
	Elems  []HudElem
	// Report lists what of the pack's HUD is not drawn, or drawn otherwise than on Bedrock.
	Report []string
	// Panels are the HUD panel markers (hud.go) a label of the overlay writes: drawn here, not
	// as a sidebar.
	Panels []string
	// Draws are the kinds of text (HudTitle, HudActionbar, HudTip) the overlay shows whole, Fades
	// those of them the client takes away after a time (hud_factory.go).
	Draws, Fades []string
	ID           string            // of the packs' HUD
	Samples      map[string]string // the texts its boxes were laid out with
	Letters      map[rune]int      // the packs' own letters' advances
	Glyphs       map[rune]int      // the packs' own characters' advances (0: no picture)
	wants        *hudWants
}

// HudElem is one control of the HUD: a picture or a label.
type HudElem struct {
	// Path is the control's key in the engine's HUD (overlays built on the engine).
	Path  string
	Name  string
	Image bool
	// Font is the picture's font, or the prefix of a label's line fonts (Font + slot number).
	// Glyph is the picture's glyph in its font (hudGlyph): the packs' pictures share one.
	Font    string
	Glyph   int
	Advance int // a picture's glyph's advance
	// Files are an item's pictures (the client's own textures) and Advances their glyphs';
	// Moving is the item whose position picks the one shown (huditem.go).
	Files    []string
	Advances []int
	Moving   string
	// Text is a label's text, or Prop the property ("#text") a binding gives it.
	Text, Prop string
	// HFrac, VFrac are the part of the text's width and height left and above the control's
	// point: 0 for a text that starts there, 0.5 for one centred on it, 1 for one ending there.
	HFrac, VFrac float64
	Lines        int    // the most lines shown
	Color        string // "#RRGGBB"
	Shadow       bool
	// Scopes are the bindings of the control and of the controls it is in, outermost first; a
	// control shows when no scope's #visible is false.
	Scopes [][]HudOp

	// Thin: its line fonts have the thin letters too (hud_picture.go), a texture for each line in
	// the client: only the labels seen to need them (Input.PicWants).
	Thin bool

	Tex    string // a picture's texture, until writeFont
	GlyphH int    // its glyph's height
}

// HudOp is a binding: a global value under a name (Alias, Name: "#hud_title_text_string"), or
// a view binding (Source, an expression, into Target).
type HudOp struct {
	Name, Alias    string
	Source, Target string
}

// HudPiece is a run of the action bar line.
type HudPiece struct {
	Text  string
	Font  string // "" the default font
	Color string // "" none
	// NoShadow: written without Java's drop shadow.
	NoShadow bool
}

// uiVarRef is a "$variable" in an expression.
var uiVarRef = regexp.MustCompile(`\$[A-Za-z_][\w.]*`)

// hudCutText is a text an expression cuts out of another: a marker.
var hudCutText = regexp.MustCompile(`-\s*(?:'([^']+)'|(\$[\w.]+))`)

// hudGlobals are the values a HUD control can read, all of them the server's.
var hudGlobals = map[string]bool{"#hud_title_text_string": true, "#hud_subtitle_text_string": true, "#hud_actionbar_text_string": true}

// HudSpaceRune is the character of the space font that is 1<<bit pixels wide (negative: as wide
// to the left).
func HudSpaceRune(bit int, negative bool) rune {
	if negative {
		return 0xE200 + rune(bit)
	}
	return 0xE100 + rune(bit)
}

// HudSpace is a run of the space font n pixels wide.
func HudSpace(n int) string {
	if n == 0 {
		return ""
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b strings.Builder
	for bit := 0; bit < hudSpaceBits && n > 0; bit++ {
		if n&(1<<bit) != 0 {
			b.WriteRune(HudSpaceRune(bit, neg))
			n &^= 1 << bit
		}
	}
	return b.String()
}

var hudAdvance = func() map[rune]int {
	m := map[rune]int{}
	ws := hudASCIIAdvances
	i := 0
	for _, r := range hudASCIIRunes {
		m[r] = int(ws[i] - '0')
		i++
	}
	m[' '] = 4
	return m
}()

// bedrockCodes are Bedrock's material colour codes, which Java does not have (or reads as a
// format), as the nearest Java colour.
var bedrockCodes = map[rune]rune{'g': '6', 'h': 'f', 'i': '7', 'j': '8', 'm': '4', 'n': 'c', 'p': '6', 'q': 'a', 's': 'b', 't': '1', 'u': 'd', 'v': '6'}

// HudText is a text as the overlay writes it in Java's ascii font, and its width there: a
// character the font has not is "?", Bedrock's own colour codes are Java's nearest, and a bold
// character is a pixel wider.
func HudText(s string) (string, int) {
	var b strings.Builder
	w := 0
	bold, code := false, false
	for _, r := range s {
		if code {
			code = false
			if j, ok := bedrockCodes[r]; ok {
				r = j
			}
			switch {
			case r == 'l' || r == 'L':
				bold = true
			case r == 'r' || r == 'R' || strings.ContainsRune("0123456789abcdefABCDEF", r):
				bold = false
			}
			b.WriteRune('§')
			b.WriteRune(r)
			continue
		}
		if r == '§' {
			code = true
			continue
		}
		a, ok := hudAdvance[r]
		if !ok {
			r, a = '?', hudAdvance['?']
		}
		if bold && r != ' ' {
			a++
		}
		b.WriteRune(r)
		w += a
	}
	return b.String(), w
}

// HudGlobals are the values the server last sent, by global binding name.
type HudGlobals map[string]string

// Pieces are the action bar line that draws the overlay with the globals g, and the text bar
// (the server's own action bar text, "" none) in the middle after it.
func (o *HudOverlay) Pieces(g HudGlobals, bar string) []HudPiece {
	var out []HudPiece
	var vals map[string]HudVal
	if o.Engine {
		vals = o.eng.overlay(g, o.Perlin)
		o.wantTexts(g)
	}
	for _, e := range o.Elems {
		var txt string
		var ok bool
		if o.Engine {
			hv := vals[e.Path]
			txt, ok = hv.Text, hv.Shown
		} else {
			txt, ok = e.value(g)
		}
		if !ok {
			continue
		}
		if e.Image {
			glyph, adv := hudGlyph(e.Glyph), e.Advance
			if len(e.Files) > 0 {
				glyph, adv = e.frame(g)
			}
			out = append(out, HudPiece{Text: glyph, Font: e.Font, Color: "#FFFFFF", NoShadow: true},
				HudPiece{Text: HudSpace(-adv), Font: HudSpaceFont})
			continue
		}
		lines := strings.Split(strings.ReplaceAll(DropUnassigned(txt), "\r", ""), "\n")
		if len(lines) > e.Lines {
			lines = lines[:e.Lines]
		}
		lo, hi := e.slots()
		thin := thinText(txt)
		top := -int(math.Round(e.VFrac * float64(len(lines)*hudLineHeight) / hudLineSlot))
		for i, l := range lines {
			ps, w := o.line(l, e, thin)
			if w == 0 {
				continue
			}
			slot := top + i*hudLineHeight/hudLineSlot
			if slot < lo || slot > hi {
				continue
			}
			for j := range ps {
				ps[j].Font = e.Font + strconv.Itoa(slot-lo)
			}
			x := -int(math.Round(e.HFrac * float64(w)))
			out = append(append(append(out, HudPiece{Text: HudSpace(x), Font: HudSpaceFont}), ps...),
				HudPiece{Text: HudSpace(-x - w), Font: HudSpaceFont})
		}
	}
	if bar != "" {
		t, w := HudText(bar)
		out = append(out, HudPiece{Text: HudSpace(-w / 2), Font: HudSpaceFont}, HudPiece{Text: t},
			HudPiece{Text: HudSpace(w/2 - w), Font: HudSpaceFont})
	}
	return out
}

// value is what e shows with the globals g, false when it is hidden.
func (e *HudElem) value(g HudGlobals) (string, bool) {
	text := e.Text
	for i, scope := range e.Scopes {
		vars := map[string]string{}
		for _, op := range scope {
			if op.Name != "" {
				v := g[op.Name]
				vars[op.Name] = v
				if op.Alias != "" {
					vars[op.Alias] = v
				}
				continue
			}
			v, err := evalUI(op.Source, vars)
			if err != nil {
				continue
			}
			if op.Target == "#visible" && !v.truth() {
				return "", false
			}
			vars[op.Target] = v.str()
		}
		if i == len(e.Scopes)-1 && e.Prop != "" {
			v, ok := vars[e.Prop]
			if !ok {
				return "", false
			}
			text = v
		}
	}
	if e.Prop != "" && len(e.Scopes) == 0 {
		return "", false
	}
	return text, true
}

// lin is a length or place on the screen: A times the screen's size (width or height) plus B
// GUI pixels.
type lin struct{ A, B float64 }

func (l lin) add(o lin) lin     { return lin{l.A + o.A, l.B + o.B} }
func (l lin) mul(f float64) lin { return lin{l.A * f, l.B * f} }
func (l lin) glsl(ui string) string {
	if l.A == 0 {
		return glslFloat(l.B)
	}
	return "(" + glslFloat(l.A) + "*" + ui + "+" + glslFloat(l.B) + ")"
}

func glslFloat(f float64) string {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.ContainsAny(s, ".e") {
		s += ".0"
	}
	return s
}

// hudRect is a control's box.
type hudRect struct{ x, y, w, h lin }

// hudLayout is a converted element's place: the point its glyphs' 0 goes to and their scale.
type hudLayout struct {
	x, y   lin
	sx, sy string // GLSL scale expressions
	alpha  float64
}

type hudUI struct {
	lines  int             // the most lines of the labels being added (0: hudMaxLines)
	sheets []hudGlyphSheet // the packs' own characters
	// pictures are the providers of the packs' HUD pictures' font.
	pictures []any
	items    int // item pictures added
	b        *builder
	defs     map[string]map[string]any // "namespace.name" and "name" -> definition
	bases    map[string]string         // the same -> the definition it is based on ("name@base")
	ov       *HudOverlay
	lays     []hudLayout
	order    []float64 // layer of each element
	panels   map[string]bool
	vars     map[string][]string
}

// hudOverlay converts the packs' HUD controls (b.res.HudOverlay).
func (b *builder) hudOverlay() {
	if b.hudOverlayEngine() {
		return
	}
	var hud map[string]any
	ui := &hudUI{b: b, defs: map[string]map[string]any{}, bases: map[string]string{}, ov: &HudOverlay{}, panels: map[string]bool{}, vars: map[string][]string{}}
	for _, s := range b.in.Packs {
		for _, name := range s.Files("ui/") {
			if !strings.HasSuffix(name, ".json") {
				continue
			}
			data, _ := s.File(name)
			var root map[string]any
			if json.Unmarshal(stripJSON(data), &root) != nil {
				continue
			}
			for _, m := range uiVariable.FindAllSubmatch(data, -1) {
				ui.vars[string(m[1])] = append(ui.vars[string(m[1])], string(m[2]))
			}
			ns, _ := root["namespace"].(string)
			for key, v := range root {
				def, ok := v.(map[string]any)
				if !ok {
					continue
				}
				n, base, _ := strings.Cut(key, "@")
				ui.defs[ns+"."+n] = def
				ui.defs[n] = def
				ui.bases[ns+"."+n] = base
				ui.bases[n] = base
			}
			if name == "ui/hud_screen.json" {
				hud = root // the top pack's
			}
		}
	}
	if hud == nil {
		return
	}
	screen := hudRect{w: lin{1, 0}, h: lin{1, 0}}
	keys := hudKeys(hud)
	for _, key := range keys {
		obj, ok := hud[key].(map[string]any)
		if !ok {
			continue
		}
		mods, _ := obj["modifications"].([]any)
		for _, m := range mods {
			mm, _ := m.(map[string]any)
			if mm == nil || mm["array_name"] != "controls" {
				continue
			}
			switch op, _ := mm["operation"].(string); op {
			case "insert_back", "insert_front", "insert_after", "insert_before":
			default:
				continue
			}
			vals, _ := mm["value"].([]any)
			for _, v := range vals {
				ui.controls(v, screen, nil, nil, 0, 0)
			}
		}
	}
	if len(ui.ov.Elems) == 0 {
		if len(ui.ov.Report) > 0 {
			b.res.HudOverlay = ui.ov
		}
		return
	}
	ui.finish()
}

// finish orders the elements, writes their fonts, the spaces and the shaders, and gives the
// overlay to the result.
func (ui *hudUI) finish() {
	b := ui.b
	// Draw order: the layers (a control's own on top of its parent's), then as listed.
	idx := make([]int, len(ui.ov.Elems))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(i, j int) bool { return ui.order[idx[i]] < ui.order[idx[j]] })
	elems := make([]HudElem, len(idx))
	lays := make([]hudLayout, len(idx))
	for n, i := range idx {
		elems[n], lays[n] = ui.ov.Elems[i], ui.lays[i]
	}
	ui.ov.Elems = elems
	ui.hudGlyphs()
	ui.thinLetters()
	if f := faceOf(withFace(0, b.lib().letters)); f != nil {
		ui.ov.Letters = f.adv[textNormal]
		b.files["assets/"+Namespace+"/textures/font/letters.png"] = f.png
	}
	for k := range elems {
		elems[k].Thin = !elems[k].Image && slices.Contains(b.in.PicWants, "hudthin|"+elems[k].Path)
		ui.writeFont(k, &elems[k])
	}
	if len(ui.pictures) > 0 {
		b.json("assets/"+Namespace+"/font/hud/pictures.json", map[string]any{"providers": ui.pictures})
	}
	ui.writeSpaces()
	b.hudShaders(lays)
	for m := range ui.panels {
		ui.ov.Panels = append(ui.ov.Panels, m)
	}
	sort.Strings(ui.ov.Panels)
	b.res.HudOverlay = ui.ov
}

func hudKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (ui *hudUI) report(name, format string, a ...any) {
	if len(ui.ov.Report) < 40 {
		ui.ov.Report = append(ui.ov.Report, "hud "+name+": "+fmt.Sprintf(format, a...))
	}
}

// controls walks a "controls" entry ({"name@ns.def": {...}}) in parent.
func (ui *hudUI) controls(v any, parent hudRect, scopes [][]HudOp, vars map[string]any, layer float64, depth int) {
	cm, _ := v.(map[string]any)
	for _, key := range hudKeys(cm) {
		child, _ := cm[key].(map[string]any)
		if child == nil {
			continue
		}
		name, ref, hasRef := strings.Cut(key, "@")
		node := child
		if hasRef {
			def := ui.resolve(ref, 0)
			if def == nil {
				if !strings.HasPrefix(ref, "common.") && !strings.HasPrefix(ref, "hud.") {
					ui.report(name, "definition %s not found", ref)
				} else {
					ui.report(name, "vanilla control %s is not drawn", ref)
				}
				continue
			}
			node = merge(def, child)
		}
		ui.control(name, node, parent, scopes, vars, layer, depth)
	}
}

// resolve is a definition with what it is based on ("name@base") merged under it.
func (ui *hudUI) resolve(ref string, depth int) map[string]any {
	key := ref
	def := ui.defs[key]
	if def == nil {
		key = ref[strings.LastIndexByte(ref, '.')+1:]
		def = ui.defs[key]
	}
	if def == nil || depth > 8 {
		return def
	}
	if base := ui.bases[key]; base != "" {
		if bd := ui.resolve(base, depth+1); bd != nil {
			return merge(bd, def)
		}
	}
	return def
}

func merge(base, over map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(over))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		out[k] = v
	}
	return out
}

// value is a property, a "$variable" resolved.
func value(node map[string]any, vars map[string]any, key string) any {
	v, ok := node[key]
	if !ok {
		return nil
	}
	for i := 0; i < 4; i++ {
		s, isStr := v.(string)
		if !isStr || !strings.HasPrefix(s, "$") {
			return v
		}
		if nv, ok := node[s]; ok {
			v = nv
		} else if nv, ok := vars[s]; ok {
			v = nv
		} else if nv, ok := node[s+"|default"]; ok {
			v = nv
		} else if nv, ok := vars[s+"|default"]; ok {
			v = nv
		} else {
			return nil
		}
	}
	return v
}

var anchorFrac = map[string][2]float64{
	"top_left": {0, 0}, "top_middle": {0.5, 0}, "top_right": {1, 0},
	"left_middle": {0, 0.5}, "center": {0.5, 0.5}, "right_middle": {1, 0.5},
	"bottom_left": {0, 1}, "bottom_middle": {0.5, 1}, "bottom_right": {1, 1},
}

// sizeTerm reads one axis of "size" or "offset": a number of pixels, or terms such as
// "100% - 4px" (% of the parent's length). auto reports a size the content gives ("default",
// "100%c"), approx one that is guessed.
func sizeTerm(v any, parent lin) (l lin, auto, approx, ok bool) {
	switch v := v.(type) {
	case float64:
		return lin{0, v}, false, false, true
	case string:
		s := strings.ReplaceAll(strings.TrimSpace(v), " ", "")
		if s == "default" {
			return lin{}, true, false, true
		}
		if s == "fill" {
			return parent, false, true, true
		}
		sign := 1.0
		for s != "" {
			i := 1
			for i < len(s) && s[i] != '+' && s[i] != '-' {
				i++
			}
			t := s[:i]
			s = s[i:]
			switch t[0] {
			case '+':
				sign, t = 1, t[1:]
			case '-':
				sign, t = -1, t[1:]
			}
			switch {
			case strings.HasSuffix(t, "px"):
				f, err := strconv.ParseFloat(t[:len(t)-2], 64)
				if err != nil {
					return lin{}, false, false, false
				}
				l = l.add(lin{0, sign * f})
			case strings.HasSuffix(t, "%"):
				f, err := strconv.ParseFloat(t[:len(t)-1], 64)
				if err != nil {
					return lin{}, false, false, false
				}
				l = l.add(parent.mul(sign * f / 100))
			case strings.Contains(t, "%"): // %c, %cm, %sm, %x, %y
				p, kind, _ := strings.Cut(t, "%")
				f, err := strconv.ParseFloat(p, 64)
				if err != nil {
					return lin{}, false, false, false
				}
				if kind == "c" || kind == "cm" {
					if f == 100 && l == (lin{}) && s == "" {
						return lin{}, true, false, true
					}
				}
				l = l.add(parent.mul(sign * f / 100))
				approx = true
			default:
				f, err := strconv.ParseFloat(t, 64)
				if err != nil {
					return lin{}, false, false, false
				}
				l = l.add(lin{0, sign * f})
			}
		}
		return l, false, approx, true
	}
	return lin{}, false, false, false
}

// control converts one control in parent.
func (ui *hudUI) control(name string, node map[string]any, parent hudRect, scopes [][]HudOp, vars map[string]any, layer float64, depth int) {
	if depth > 24 || len(ui.ov.Elems) >= hudMaxElems {
		return
	}
	// Variables a control sets are its children's too.
	nv := make(map[string]any, len(vars))
	for k, v := range vars {
		nv[k] = v
	}
	for k, v := range node {
		if strings.HasPrefix(k, "$") {
			nv[k] = v
		}
	}
	vars = nv
	if ig, _ := value(node, vars, "ignored").(bool); ig {
		return
	}
	if vis, ok := value(node, vars, "visible").(bool); ok && !vis {
		return
	}
	typ, _ := value(node, vars, "type").(string)
	if _, ok := node["anims"]; ok {
		ui.report(name, "animations are not played")
	}
	// Bindings.
	var ops []HudOp
	list, _ := node["bindings"].([]any)
	for _, b := range list {
		m, _ := b.(map[string]any)
		if m == nil {
			continue
		}
		bt, _ := m["binding_type"].(string)
		bn, _ := m["binding_name"].(string)
		switch bt {
		case "", "global":
			if bn == "" {
				continue
			}
			if !hudGlobals[bn] {
				ui.report(name, "binding %s is not sent to Java", bn)
				return
			}
			alias, _ := m["binding_name_override"].(string)
			ops = append(ops, HudOp{Name: bn, Alias: alias})
		case "view":
			src, _ := m["source_property_name"].(string)
			tgt, _ := m["target_property_name"].(string)
			if src == "" || tgt == "" {
				continue
			}
			src = ui.expandVars(src, node, vars)
			if _, err := evalUI(src, ui.probeVars(ops)); err != nil && err != errUnknown {
				ui.report(name, "binding expression %q is not understood", src)
				return
			}
			ops = append(ops, HudOp{Source: src, Target: tgt})
		default:
			ui.report(name, "%s bindings are not drawn", bt)
			return
		}
	}
	if len(ops) > 0 {
		scopes = append(scopes[:len(scopes):len(scopes)], ops)
	}
	if l, ok := value(node, vars, "layer").(float64); ok {
		layer += l
	}
	if a, ok := value(node, vars, "alpha").(float64); ok && a <= 0 {
		return
	}

	// Box.
	var w, h lin
	var wAuto, hAuto bool
	size, _ := value(node, vars, "size").([]any)
	if len(size) == 2 {
		var ok1, ok2, ap1, ap2 bool
		w, wAuto, ap1, ok1 = sizeTerm(size[0], parent.w)
		h, hAuto, ap2, ok2 = sizeTerm(size[1], parent.h)
		if !ok1 || !ok2 {
			ui.report(name, "size %v not understood", size)
			return
		}
		if ap1 || ap2 {
			ui.report(name, "size %v is approximated", size)
		}
	} else if typ == "label" {
		wAuto, hAuto = true, true
	} else {
		w, h = parent.w, parent.h
	}
	var ox, oy lin
	if off, _ := value(node, vars, "offset").([]any); len(off) == 2 {
		var ok1, ok2 bool
		ox, _, _, ok1 = sizeTerm(off[0], parent.w)
		oy, _, _, ok2 = sizeTerm(off[1], parent.h)
		if !ok1 || !ok2 {
			ui.report(name, "offset %v not understood", off)
		}
	}
	from, to := [2]float64{0.5, 0.5}, [2]float64{0.5, 0.5}
	if a, ok := value(node, vars, "anchor_from").(string); ok {
		if f, ok := anchorFrac[a]; ok {
			from = f
		}
	}
	if a, ok := value(node, vars, "anchor_to").(string); ok {
		if f, ok := anchorFrac[a]; ok {
			to = f
		}
	}
	// The point of the parent the control is anchored at, and the control's top left.
	px := parent.x.add(parent.w.mul(from[0])).add(ox)
	py := parent.y.add(parent.h.mul(from[1])).add(oy)

	switch typ {
	case "image":
		if ui.image(name, node, vars, px, py, &w, &h, wAuto || hAuto, to, scopes, layer) {
			wAuto, hAuto = false, false
		}
	case "label":
		ui.label(name, node, vars, px, py, w, h, wAuto, hAuto, to, scopes, layer)
		return
	case "panel", "stack_panel", "":
	default:
		ui.report(name, "%s controls are not drawn", typ)
		return
	}
	if wAuto || hAuto {
		ui.report(name, "panel size from its content is taken as its parent's")
		if wAuto {
			w = parent.w
		}
		if hAuto {
			h = parent.h
		}
	}
	box := hudRect{x: px.add(w.mul(-to[0])), y: py.add(h.mul(-to[1])), w: w, h: h}
	if typ == "stack_panel" {
		vertical := value(node, vars, "orientation") != "horizontal"
		cursor := lin{}
		children, _ := node["controls"].([]any)
		for _, c := range children {
			cm, _ := c.(map[string]any)
			for _, key := range hudKeys(cm) {
				child, _ := cm[key].(map[string]any)
				cname, ref, hasRef := strings.Cut(key, "@")
				if hasRef {
					if def := ui.resolve(ref, 0); def != nil {
						child = merge(def, child)
					}
				}
				if child == nil {
					continue
				}
				// Each child gets the stack's box from the cursor on, as long as its own size.
				cw, ch := box.w, box.h
				if cs, _ := value(child, vars, "size").([]any); len(cs) == 2 {
					if l, auto, _, ok := sizeTerm(cs[0], box.w); ok && !auto {
						cw = l
					} else if auto && !vertical {
						cw = lin{}
						ui.report(cname, "width from content in a horizontal stack is taken as 0")
					}
					if l, auto, _, ok := sizeTerm(cs[1], box.h); ok && !auto {
						ch = l
					} else if auto && vertical {
						ch = lin{0, hudLineHeight}
					}
				} else if t, _ := value(child, vars, "type").(string); t == "label" && vertical {
					ch = lin{0, hudLineHeight}
				}
				slot := box
				if vertical {
					slot.y, slot.h = box.y.add(cursor), ch
					cursor = cursor.add(ch)
				} else {
					slot.x, slot.w = box.x.add(cursor), cw
					cursor = cursor.add(cw)
				}
				ui.control(cname, child, slot, scopes, vars, layer, depth+1)
			}
		}
		return
	}
	if children, ok := node["controls"].([]any); ok {
		for _, c := range children {
			ui.controls(c, box, scopes, vars, layer, depth+1)
		}
	}
	if f, _ := node["factory"].(map[string]any); f != nil {
		ui.report(name, "factories are not drawn")
	}
}

// expandVars puts the values of the "$variables" an expression names in it, quoted.
func (ui *hudUI) expandVars(src string, node, vars map[string]any) string {
	return uiVarRef.ReplaceAllStringFunc(src, func(v string) string {
		val := value(map[string]any{"x": v}, merge(vars, node), "x")
		if s, ok := val.(string); ok && !strings.HasPrefix(s, "$") {
			return "'" + s + "'"
		}
		if f, ok := val.(float64); ok {
			return glslFloat(f)
		}
		if vs := ui.vars[v]; len(vs) == 1 {
			return "'" + vs[0] + "'"
		}
		return v
	})
}

// probeVars are names for checking an expression's syntax.
func (ui *hudUI) probeVars(ops []HudOp) map[string]string {
	m := map[string]string{}
	for g := range hudGlobals {
		m[g] = ""
	}
	for _, op := range ops {
		if op.Alias != "" {
			m[op.Alias] = ""
		}
		if op.Target != "" {
			m[op.Target] = ""
		}
	}
	return m
}

func colourOf(v any) (string, bool) {
	a, _ := v.([]any)
	if len(a) < 3 {
		return "", false
	}
	var c [3]int
	for i := 0; i < 3; i++ {
		f, ok := a[i].(float64)
		if !ok {
			return "", false
		}
		c[i] = int(math.Round(math.Max(0, math.Min(1, f)) * 255))
	}
	return fmt.Sprintf("#%02X%02X%02X", c[0], c[1], c[2]), true
}

func (ui *hudUI) add(e HudElem, l hudLayout, layer float64) {
	ui.ov.Elems = append(ui.ov.Elems, e)
	ui.lays = append(ui.lays, l)
	ui.order = append(ui.order, layer)
}

// image adds a picture; true when its size (*w, *h) is known.
func (ui *hudUI) image(name string, node, vars map[string]any, px, py lin, wp, hp *lin, auto bool, to [2]float64, scopes [][]HudOp, layer float64) bool {
	w, h := *wp, *hp
	tex, _ := value(node, vars, "texture").(string)
	if tex == "" || strings.HasPrefix(tex, "#") {
		ui.report(name, "picture without a fixed texture")
		return false
	}
	data, tga, ok := ui.b.findTextureIn("", tex)
	if !ok {
		if file := gamePicture(tex); file != "" && !auto {
			a, ok := value(node, vars, "alpha").(float64)
			if !ok {
				a = 1
			}
			ui.gamePictures(HudElem{Name: name, Files: []string{file}, Scopes: scopes},
				px.add(w.mul(-to[0])), py.add(h.mul(-to[1])), w, h, a, layer)
			return true
		}
		ui.report(name, "texture %s not in the pack", tex)
		return false
	}
	var img image.Image
	var err error
	if tga {
		img, err = decodeTGA(data)
	} else {
		img, err = png.Decode(bytes.NewReader(data))
	}
	if err != nil || img.Bounds().Dx() < 1 || img.Bounds().Dy() < 1 {
		ui.report(name, "texture %s unreadable", tex)
		return false
	}
	src := image.NewNRGBA(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
	draw.Draw(src, src.Bounds(), img, img.Bounds().Min, draw.Src)
	if u, us := value(node, vars, "uv"), value(node, vars, "uv_size"); u != nil && us != nil {
		ux, uy, ok1 := pair(u)
		uw, uh, ok2 := pair(us)
		r := image.Rect(int(ux), int(uy), int(ux+uw), int(uy+uh)).Intersect(src.Bounds())
		if ok1 && ok2 && !r.Empty() {
			c := image.NewNRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
			draw.Draw(c, c.Bounds(), src, r.Min, draw.Src)
			src = c
		}
	}
	if _, ok := node["nineslice_size"]; ok {
		ui.report(name, "nineslice picture is stretched")
	}
	if t, _ := value(node, vars, "tiled").(bool); t {
		ui.report(name, "tiled picture is stretched")
	}
	if _, ok := node["clip_ratio"]; ok {
		ui.report(name, "clipped picture is drawn whole")
	}
	if auto {
		w, h = lin{0, float64(src.Bounds().Dx())}, lin{0, float64(src.Bounds().Dy())}
		*wp, *hp = w, h
	}
	if ui.ov.Engine {
		return ui.tiles(name, tex, node, src, px.add(w.mul(-to[0])), py.add(h.mul(-to[1])), w, h, layer)
	}
	src = fitGlyph(src)
	gw, gh := src.Bounds().Dx(), src.Bounds().Dy()
	// Java draws a glyph as wide as its last column with a pixel in it, and moves on one more.
	trim := 0
	for x := gw - 1; x >= 0 && trim == 0; x-- {
		for y := 0; y < gh; y++ {
			if src.NRGBAAt(x, y).A != 0 {
				trim = x + 1
				break
			}
		}
	}
	if trim == 0 {
		return false // nothing to draw
	}
	var buf bytes.Buffer
	if encodePNG(&buf, src) != nil {
		return false
	}
	k := len(ui.ov.Elems)
	file := ui.b.safeName("hudtex", strings.TrimPrefix(strings.ToLower(tex), "textures/"))
	ui.b.files["assets/"+Namespace+"/textures/hud/"+file+".png"] = buf.Bytes()
	alpha := 1.0
	if a, ok := value(node, vars, "alpha").(float64); ok {
		alpha = a
	}
	e := HudElem{Name: name, Image: true, Advance: trim + 1, Scopes: scopes, Font: Namespace + ":hud/e" + strconv.Itoa(k)}
	e.Tex, e.GlyphH = "hud/"+file, gh
	ui.add(e, hudLayout{
		x: px.add(w.mul(-to[0])), y: py.add(h.mul(-to[1])),
		sx:    "(" + w.glsl("ui.x") + "/" + glslFloat(float64(gw)) + ")",
		sy:    "(" + h.glsl("ui.y") + "/" + glslFloat(float64(gh)) + ")",
		alpha: alpha,
	}, layer)
	return true
}

// fitGlyph shrinks a picture larger than a glyph can be.
func fitGlyph(src *image.NRGBA) *image.NRGBA {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if w <= hudMaxGlyph && h <= hudMaxGlyph {
		return src
	}
	f := float64(hudMaxGlyph) / float64(max(w, h))
	nw, nh := max(1, int(float64(w)*f)), max(1, int(float64(h)*f))
	out := image.NewNRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		for x := 0; x < nw; x++ {
			out.SetNRGBA(x, y, src.NRGBAAt(int(float64(x)/f), int(float64(y)/f)))
		}
	}
	return out
}

func (ui *hudUI) label(name string, node, vars map[string]any, px, py, w, h lin, wAuto, hAuto bool, to [2]float64, scopes [][]HudOp, layer float64) {
	e := HudElem{Name: name, Color: "#FFFFFF", Lines: max(hudMaxLines, ui.lines), Scopes: scopes}
	txt, _ := value(node, vars, "text").(string)
	switch {
	case strings.HasPrefix(txt, "#"):
		e.Prop = txt
		found := false
		for _, sc := range scopes {
			for _, op := range sc {
				if op.Target == txt || op.Alias == txt || op.Name == txt {
					found = true
				}
			}
		}
		if !found {
			ui.report(name, "text %s is not sent to Java", txt)
			return
		}
		if len(scopes) > 0 {
			for _, op := range scopes[len(scopes)-1] {
				if op.Target != txt || op.Source == "" {
					continue
				}
				for _, m := range hudCutText.FindAllStringSubmatch(op.Source, -1) {
					cut := m[1]
					if m[2] != "" {
						if vs := ui.vars[m[2]]; len(vs) == 1 {
							cut = vs[0]
						}
					}
					if cut != "" {
						ui.panels[cut] = true
					}
				}
			}
		}
		// The text read straight from a global under its own name: the last scope has it.
		if len(scopes) == 0 || !scopeHas(scopes[len(scopes)-1], txt) {
			ui.report(name, "text %s comes from a parent's binding: shown when the label has its own", txt)
			return
		}
	case txt == "":
		return
	default:
		e.Text = txt
	}
	if c, ok := colourOf(value(node, vars, "color")); ok {
		e.Color = c
	}
	e.Shadow, _ = value(node, vars, "shadow").(bool)
	scale := 1.0
	if f, ok := value(node, vars, "font_scale_factor").(float64); ok && f > 0 {
		scale = f
	}
	if ft, _ := value(node, vars, "font_type").(string); ft != "" && ft != "default" && ft != "rune" {
		ui.report(name, "font %s is drawn in the default font", ft)
	}
	align := 0.0
	switch value(node, vars, "text_alignment") {
	case "center":
		align = 0.5
	case "right":
		align = 1
	}
	// The point the text's 0 is at: for a text as wide as itself the anchor point, else the
	// box's left, middle or right by the alignment.
	x, y := px, py
	if wAuto {
		e.HFrac = to[0]
	} else {
		x = px.add(w.mul(-to[0])).add(w.mul(align))
		e.HFrac = align
	}
	if hAuto {
		e.VFrac = to[1]
	} else {
		y = py.add(h.mul(-to[1]))
		if n := h.B; h.A == 0 && n > 0 {
			e.Lines = max(1, min(max(hudMaxLines, ui.lines), int(n/scale)/hudLineHeight))
		}
	}
	if a, ok := value(node, vars, "alpha").(float64); ok && a <= 0 {
		return
	}
	alpha := 1.0
	if a, ok := value(node, vars, "alpha").(float64); ok {
		alpha = a
	}
	s := glslFloat(scale)
	ui.add(e, hudLayout{x: x, y: y, sx: s, sy: s, alpha: alpha}, layer)
}

func scopeHas(ops []HudOp, prop string) bool {
	for _, op := range ops {
		if op.Target == prop || op.Alias == prop || (op.Name == prop && op.Alias == "") {
			return true
		}
	}
	return false
}

// writeFont writes element k's font: a picture's glyph, or a label's line fonts (copies of
// Java's ascii font, one per line slot). The packs' pictures are glyphs of one font (a glyph's
// height and ascent are its provider's); an item's, textures of the client's own, keep a font of
// their own, so one a client does not have takes only its element along.
func (ui *hudUI) writeFont(k int, e *HudElem) {
	region := (k + 1) * hudRegion
	if e.Image {
		e.Font = Namespace + ":hud/e" + strconv.Itoa(k)
		if len(e.Files) > 0 {
			var provs []any
			for i, f := range e.Files {
				provs = append(provs, map[string]any{"type": "bitmap", "file": "minecraft:" + f + ".png",
					"height": e.GlyphH, "ascent": 7 - region, "chars": []string{hudGlyph(i)}})
			}
			ui.b.json("assets/"+Namespace+"/font/hud/e"+strconv.Itoa(k)+".json", map[string]any{"providers": provs})
			return
		}
		e.Font, e.Glyph = Namespace+":hud/pictures", k
		ui.pictures = append(ui.pictures, map[string]any{"type": "bitmap", "file": Namespace + ":" + e.Tex + ".png",
			"height": e.GlyphH, "ascent": 7 - region, "chars": []string{hudGlyph(k)}})
		return
	}
	var chars []string
	_ = json.Unmarshal([]byte(hudASCIIChars), &chars)
	e.Font = Namespace + ":hud/e" + strconv.Itoa(k) + "_"
	lo, hi := e.slots()
	for j := lo; j <= hi; j++ {
		ui.b.json(fmt.Sprintf("assets/%s/font/hud/e%d_%d.json", Namespace, k, j-lo), map[string]any{"providers": ui.lineFont(7-region-j*hudLineSlot, chars, e.Thin)})
	}
}

// writeSpaces writes the space font.
func (ui *hudUI) writeSpaces() {
	adv := map[string]int{}
	for bit := 0; bit < hudSpaceBits; bit++ {
		adv[string(HudSpaceRune(bit, false))] = 1 << bit
		adv[string(HudSpaceRune(bit, true))] = -(1 << bit)
	}
	ui.b.json("assets/"+Namespace+"/font/hud/space.json", map[string]any{"providers": []any{
		map[string]any{"type": "space", "advances": adv},
	}})
}
