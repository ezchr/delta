package javapack

import (
	"encoding/json"
	"fmt"
	"image"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// The scoreboard's sidebar as a pack draws it: the controls of ui/hud_screen.json that read the
// scoreboard, and the game's own sidebar (ui/scoreboards.json) as packs change it, laid out with
// the objective's title and lines (uidraw_tree.go) and drawn inside Java's own sidebar.
//
// Java draws the sidebar's title and, 9 pixels apart under it, up to fifteen lines, at the right
// edge and around the middle of the screen at any GUI scale:
//
//	x = width - w - 3                w the widest of the title and the lines
//	y = height/2 - 6n - 9 + 9i       n the number of lines, i = 0 the title
//	background: from x - 2 to width - 1
//
// Title and lines are text, so they hold the pictures' glyphs and spaces as a dialog's body does
// (uidraw_pack.go). Every line here is SideWidth wide, -4: the background is then from width - 1
// to width - 1, nothing, with no shader; every line starts at width + 1 and steps back to its
// glyphs. Compared with the HUD overlay's action bar (hudoverlay.go) the client keeps the sidebar
// (nothing is sent again before it fades), a changed line is one small packet, the server's
// action bar and titles stay free, and shader mods have no shader of ours to replace.
//
// Java's sidebar is always at the right middle. A pack's that is elsewhere is drawn there too.

const (
	// SideWidth is how wide every line is for the client: the sidebar's background is none.
	SideWidth = -4
	// SideMaxLines is the most lines under the title Java shows.
	SideMaxLines = 15
	// sideMaxDY is the lowest a glyph stands below its line: a tall sidebar's lower part hangs
	// from the last line, and glyphs that overlap go on one line (all of a sidebar at most)
	// from the last line.
	sideMaxDY = uiRow*(SideMaxLines+1) + uiMaxDY
	sideFont  = Namespace + ":sb"
	// sideReach is how far from the right edge or the middle a sidebar keeps its place.
	sideReach = 40
	// sideBackground is the opacity of the game's sidebar background, a setting of the client's
	// the server does not know.
	sideBackground = "0.4"
)

// SideFont is the sidebar's font of letters dy pixels below a line's top.
func SideFont(dy int) string { return sideFont + strconv.Itoa(dy) }

// The pictures' glyphs stand as low as the whole sidebar, the letters do not, so the pictures are
// in fonts of their own, each with sidePictureDYs heights at most: a height and ascent are a
// provider's, the glyphs of each height have code points of their own.
const sidePictureDYs = 16

// planeSlots is how many copies of span glyphs a font holds, of the slots asked for, and how many
// of them go in one private use plane (15 and 16, which planeRune counts through).
func planeSlots(span, slots int) (font, plane int) {
	plane = max(1, 0xFFF0/max(1, span))
	return max(1, min(slots, 2*plane)), plane
}

// planeRune is the first character of copy slot of span glyphs, plane copies to a plane.
func planeRune(slot, plane, span int) rune {
	return rune(0xF0000 + slot/plane*0x10000 + slot%plane*span)
}

// picture is the font and the character that draw glyph r of the sheets dy pixels below a line's
// top.
func (a *SideAtlas) picture(r rune, dy int) (string, rune) {
	per, plane := planeSlots(int(a.span), sidePictureDYs)
	return sideFont + "p" + strconv.Itoa(dy/per), planeRune(dy%per, plane, int(a.span)) + r - a.first
}

// SideData is what the scoreboard gives the sidebar.
type SideData struct {
	Title string
	Lines []SideLine
}

// SideLine is a line of the sidebar: its text and its number.
type SideLine struct{ Name, Score string }

// SideAtlas draws a pack's sidebar.
type SideAtlas struct {
	lib, game *uiLib // game: the game's own, to tell when a pack leaves it as it is; nil unknown
	// gameOnce and gameFn make game when first needed, for an atlas read back from disk.
	gameOnce *sync.Once
	gameFn   func() *uiLib
	at       *DrawAtlas
	maxDY    int
	// textDY is the lowest the letters' fonts go; 0 while converting, when seenText takes the
	// lowest a text of any layout stands.
	textDY, seenText int
	// first, span: the sheets' glyphs are the characters first to first+span-1, which the picture
	// fonts have at code points of their own; span 0: the sheets are in the letters' fonts.
	first, span rune
}

// SideView is a sidebar drawn: the runs of its title and of the lines under it.
type SideView struct {
	Title []DrawRun
	Lines [][]DrawRun
	W, H  int
}

// collection is what line i gives the sidebar's collections.
func (d *SideData) collection(name string, i int) map[string]string {
	var l SideLine
	if i >= 0 && i < len(d.Lines) {
		l = d.Lines[i]
	}
	switch name {
	case "scoreboard_players", "scoreboard_scores":
		return map[string]string{"#player_name_sidebar": l.Name, "#player_score_sidebar": l.Score}
	}
	return nil
}

// ---- the pack's controls ----

const sideControl = "scoreboard.scoreboard_sidebar"

var sideBinding = regexp.MustCompile(`#objective_sidebar_name|#player_name_sidebar|#player_score_sidebar|scoreboard_players`)

// modifyInner applies the definitions of one file whose names are paths ("sidebar/main"): each
// changes the control of that name inside the first one.
func (lib *uiLib) modifyInner(slash map[string]map[string]any, isGame bool) {
	names := make([]string, 0, len(slash))
	for n := range slash {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, full := range names {
		parts := strings.Split(full, "/")
		def := lib.defs[parts[0]]
		if def == nil {
			continue
		}
		if m, ok := lib.modifiedInner(def, parts[1:], slash[full]); ok {
			lib.defs[parts[0]] = m
			if !isGame {
				delete(lib.game, parts[0])
			}
		}
	}
}

func (lib *uiLib) modifiedInner(def map[string]any, path []string, over map[string]any) (map[string]any, bool) {
	if len(path) == 0 {
		return uiModify(def, over), true
	}
	controls, _ := def["controls"].([]any)
	for i, c := range controls {
		cm, _ := c.(map[string]any)
		for key, v := range cm {
			name, ref, _ := strings.Cut(key, "@")
			body, _ := v.(map[string]any)
			if name != path[0] || body == nil {
				continue
			}
			if ref != "" {
				// What the body does not have comes from its base.
				if base, _ := lib.resolved(ref, 0); base != nil {
					body = mergeDef(base, body)
				}
			}
			m, ok := lib.modifiedInner(body, path[1:], over)
			if !ok {
				return nil, false
			}
			child := make(map[string]any, len(cm))
			for k, v := range cm {
				child[k] = v
			}
			child[key] = m
			list := append([]any(nil), controls...)
			list[i] = child
			out := mergeDef(def, nil)
			out["controls"] = list
			return out, true
		}
	}
	return nil, false
}

// readsSide reports whether a control or one inside it reads the scoreboard; own leaves out the
// game's sidebar control (by name).
func (lib *uiLib) readsSide(v any, own bool, depth int) bool {
	if depth > 40 {
		return false
	}
	switch t := v.(type) {
	case string:
		return sideBinding.MatchString(t)
	case []any:
		for _, e := range t {
			if lib.readsSide(e, own, depth+1) {
				return true
			}
		}
	case map[string]any:
		for k, e := range t {
			if _, ref, ok := strings.Cut(k, "@"); ok && !strings.HasPrefix(ref, "$") {
				if ref == sideControl && own {
					continue
				}
				if base, _ := lib.resolved(ref, 0); base != nil && lib.readsSide(base, own, depth+1) {
					return true
				}
			}
			if lib.readsSide(e, own, depth+1) {
				return true
			}
		}
	}
	return false
}

// sideControls are the HUD's controls that show the scoreboard, nil when no pack changes how
// it looks.
func (lib *uiLib) sideControls() []any {
	var out []any
	packs := false
	var collect func(def map[string]any, depth int)
	collect = func(def map[string]any, depth int) {
		controls, _ := def["controls"].([]any)
		for _, c := range controls {
			cm, _ := c.(map[string]any)
			for key, v := range cm {
				body, _ := v.(map[string]any)
				one := map[string]any{key: v}
				if body == nil || !lib.readsSide(one, false, 0) {
					continue
				}
				_, ref, _ := strings.Cut(key, "@")
				inner := body
				if ref != "" {
					if base, _ := lib.resolved(ref, 0); base != nil {
						inner = mergeDef(base, body)
					}
				}
				if ref != sideControl && depth < 8 && !lib.readsSide(one, true, 0) && inner["type"] != "image" && inner["size"] == nil {
					collect(inner, depth+1) // a part of the HUD that holds the game's sidebar
					continue
				}
				out = append(out, one)
				packs = packs || ref != sideControl
			}
		}
	}
	if root, _ := lib.resolved("hud.root_panel", 0); root != nil {
		collect(root, 0)
	}
	for full := range lib.defs {
		if strings.HasPrefix(full, sideControl) && !lib.game[full] {
			packs = true
		}
	}
	if !packs {
		return nil
	}
	return out
}

// sideMarkers are the texts the sidebar's controls cut out of its title and lines.
func (lib *uiLib) sideMarkers() []string {
	set := map[string]bool{}
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > 40 {
			return
		}
		switch t := v.(type) {
		case []any:
			for _, e := range t {
				walk(e, depth+1)
			}
		case map[string]any:
			if src, ok := t["source_property_name"].(string); ok {
				for _, m := range hudCutText.FindAllStringSubmatch(src, -1) {
					cut := m[1]
					if m[2] != "" {
						cut, _ = lib.vars[m[2]].(string)
					}
					if len([]rune(cut)) >= 3 { // shorter: a sign the text is cut at
						set[cut] = true
					}
				}
			}
			for k, e := range t {
				if _, ref, ok := strings.Cut(k, "@"); ok {
					if base, _ := lib.resolved(ref, 0); base != nil {
						walk(base, depth+1)
					}
				}
				if ref, ok := e.(string); ok && k == "control_name" { // a factory's
					if base, _ := lib.resolved(ref, 0); base != nil {
						walk(base, depth+1)
					}
				}
				walk(e, depth+1)
			}
		}
	}
	walk(lib.side, 0)
	out := make([]string, 0, len(set))
	for m := range set {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) || len(out[i]) == len(out[j]) && out[i] < out[j] })
	return out
}

// ---- layout ----

// layoutSide lays the sidebar out; its place is in the list's X0 and Y0 (on the canvas).
func (lib *uiLib) layoutSide(d *SideData, showAll bool) (*DrawList, bool) {
	dd := &DrawData{Side: d, showAll: showAll, seenAll: showAll}
	b := &uiBuild{lib: lib, data: dd, toggles: map[string]*uiInst{}, scale: 1, elem: -1, globals: map[string]string{
		"#objective_sidebar_name": d.Title, "#scoreboard_sidebar_visible": "true",
		"#scoreboard_sidebar_size":      strconv.Itoa(len(d.Lines)),
		"#objective_background_opacity": sideBackground, "#scoreboard_objective_background_opacity": sideBackground,
		"#hud_title_text_string": "", "#hud_subtitle_text_string": "", "#hud_actionbar_text_string": "",
	}}
	root := b.inst("root", "root", map[string]any{"type": "panel", "controls": lib.side}, lib.vars, -1, 0)
	if root == nil || len(b.missing) > 0 {
		return &DrawList{Missing: b.missing}, false
	}
	root.x, root.y, root.w, root.h = 0, 0, uiCanvasW, uiCanvasH
	b.layoutKids(root)
	out := &DrawList{}
	b.emit(root, out, 0, nil)
	if len(out.Ops) == 0 || len(out.Missing) > 0 {
		return out, false
	}
	out.finish()
	return out, true
}

// viewsLast are a control's bindings with the view bindings after those that give them their
// values, and once more for views that read other views: the client runs them as values come,
// not in the order they are written.
func viewsLast(list []any) []any {
	var data, views []any
	for _, raw := range list {
		if m, _ := raw.(map[string]any); m != nil && m["binding_type"] == "view" {
			views = append(views, raw)
		} else {
			data = append(data, raw)
		}
	}
	if len(views) < 2 {
		return append(data, views...)
	}
	return append(append(data, views...), views...)
}

// sideExtent is extent, except that "100%c" of a sidebar's panel is the sum of its children
// ("100%cm" the biggest).
func (b *uiBuild) sideExtent(n *uiInst, axis int, size any, pw, ph float64) float64 {
	s, _ := size.(string)
	if b.data.Side == nil || n.typ == "stack_panel" || !strings.Contains(s, "%c") || strings.Contains(s, "%cm") {
		return b.extent(n, axis, pw, ph)
	}
	total := 0.0
	for _, k := range b.shown(n.kids) {
		save := *k
		if axis == 1 {
			b.size(k, n.w, 0)
			total += k.h
		} else {
			b.size(k, 0, 0)
			total += k.w
		}
		k.w, k.h = save.w, save.h
	}
	return total
}

// stackStart reports whether a sidebar's stack puts its children at its left or top whatever
// their anchors: it does without use_child_anchors (the game's names are at the left, its
// numbers, in a stack that has it, at the right).
func (b *uiBuild) stackStart(n *uiInst) bool {
	on, _ := b.val(n, "use_child_anchors").(bool)
	return b.data.Side != nil && !on
}

// siblingWidth widens a control with inherit_max_sibling_width to its widest sibling.
func (b *uiBuild) siblingWidth(k *uiInst, kids []*uiInst, parent *uiInst) {
	if b.data.Side == nil {
		return
	}
	if on, _ := b.val(k, "inherit_max_sibling_width").(bool); !on {
		return
	}
	for _, s := range kids {
		if s != k {
			b.size(s, parent.w, parent.h)
			k.w = math.Max(k.w, s.w)
		}
	}
}

// sideLines are the lines of a label that fit its height.
func (b *uiBuild) sideLines(n *uiInst, lines []string) []string {
	if most := max(1, int(n.h+0.5)/lineHeight); len(lines) > most {
		return lines[:most]
	}
	return lines
}

// sideTexture is a picture of the sidebar by its texture and the looks the control gives it (an
// opacity, a nine-slice of its own), "" when it shows nothing or cannot be drawn.
func (b *uiBuild) sideTexture(n *uiInst, tex string, out *DrawList) string {
	for _, k := range []string{"uv", "uv_size", "clip_ratio", "tiled"} {
		if v := b.val(n, k); v != nil && v != false {
			out.miss(k + " of " + tex)
			return ""
		}
	}
	alpha := 1.0
	switch v := b.val(n, "alpha").(type) {
	case float64:
		alpha = v
	case string:
		if f, err := strconv.ParseFloat(n.props[v], 64); err == nil {
			alpha = f
		}
	}
	if v, ok := n.props["#alpha"]; ok {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			alpha = f
		}
	}
	if alpha <= 0 {
		return ""
	}
	look := sideLook{alpha: 255}
	if alpha < 1 {
		look.alpha = max(1, round(alpha*255))
	}
	switch v := b.val(n, "nineslice_size").(type) {
	case float64:
		look.nine, look.isNine = [4]int{int(v), int(v), int(v), int(v)}, v > 0
	case []any:
		for i := range v {
			f, _ := v[i].(float64)
			if i < 4 {
				look.nine[i] = int(f)
			}
		}
		if len(v) == 2 {
			look.nine[2], look.nine[3] = look.nine[0], look.nine[1]
		}
		look.isNine = len(v) == 2 || len(v) == 4
	}
	return look.key(tex)
}

type sideLook struct {
	alpha  int
	nine   [4]int
	isNine bool
}

func (l sideLook) key(tex string) string {
	if l.alpha == 255 && !l.isNine {
		return tex
	}
	s := tex + "|" + strconv.Itoa(l.alpha)
	if l.isNine {
		s += fmt.Sprintf("|%d|%d|%d|%d", l.nine[0], l.nine[1], l.nine[2], l.nine[3])
	}
	return s
}

// sideLookOf reads a key back.
func sideLookOf(key string) (string, sideLook) {
	p := strings.Split(key, "|")
	l := sideLook{alpha: 255}
	if len(p) > 1 {
		l.alpha, _ = strconv.Atoi(p[1])
	}
	if len(p) == 6 {
		l.isNine = true
		for i := range l.nine {
			l.nine[i], _ = strconv.Atoi(p[2+i])
		}
	}
	return p[0], l
}

// ---- the atlas ----

// drawSidebar builds the sidebar's own glyphs and fonts when a pack changes how it looks.
func (b *builder) drawSidebar() {
	lib := b.lib()
	if len(lib.side) == 0 {
		return
	}
	b.res.SideMarkers = lib.sideMarkers()
	sa := &SideAtlas{lib: lib, at: &DrawAtlas{lib: lib, nine: map[string]*nineInfo{}, plain: map[string]*plainInfo{}, bars: map[barKey]glyphRef{}, fine: true}}
	if b.in.GameUI != nil {
		// The game's own sidebar, to leave the client's where a pack does not change it.
		sa.game = gameSideLib(b.in.GameUI)
	}

	// The pictures the sidebar draws and their sizes: for every text its controls look for, in
	// the title and in the lines, with up to fifteen lines; and with every control shown.
	texts := map[string]bool{"": true}
	raw, _ := json.Marshal(lib.side)
	all := string(raw)
	for full, d := range lib.defs {
		if !lib.game[full] && (strings.HasPrefix(full, "hud.") || strings.HasPrefix(full, "scoreboard.")) && lib.readsSide(d, false, 0) {
			r, _ := json.Marshal(d)
			all += string(r)
		}
	}
	for _, m := range uiQuoted.FindAllStringSubmatch(all, -1) {
		texts[m[1]] = true
	}
	list := make([]string, 0, len(texts))
	for t := range texts {
		list = append(list, t)
	}
	sort.Strings(list)
	if len(list) > 48 {
		list = list[:48]
	}
	seen := map[string]map[[2]int]bool{}
	var why []string
	drawn, tall := false, 0
	var layouts []*SideData
	see := func(d *SideData, showAll bool) {
		if !showAll {
			layouts = append(layouts, d)
		}
		dl, ok := lib.layoutSide(d, showAll)
		if !ok {
			if len(dl.Missing) > 0 {
				why = dl.Missing
			}
			return
		}
		drawn = true
		if !showAll {
			tall = max(tall, dl.H)
		}
		for _, im := range dl.Images {
			if seen[im.Tex] == nil {
				seen[im.Tex] = map[[2]int]bool{}
			}
			seen[im.Tex][[2]int{im.W, im.H}] = true
		}
	}
	for _, t := range list {
		for n := 0; n <= SideMaxLines; n++ {
			inTitle, inLines := &SideData{Title: t + "a"}, &SideData{Title: "a"}
			for i := 0; i < n; i++ {
				inTitle.Lines = append(inTitle.Lines, SideLine{"a", "1"})
				inLines.Lines = append(inLines.Lines, SideLine{t + "a", "1"})
			}
			see(inTitle, false)
			see(inLines, false)
			if t == "" {
				see(inTitle, true)
			}
		}
	}
	if !drawn {
		b.res.Stats.miss("sidebar: not drawn (%s)", strings.Join(why, ", "))
		return
	}

	ab := &atlasBuilder{next: spaceBase + 32, glyphs: map[[2]int][]*uiGlyph{}, byHash: map[string]glyphRef{}}
	alphas := map[uint8]bool{}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		tex, look := sideLookOf(key)
		t := lib.textures[tex]
		if t == nil {
			continue
		}
		img := t.decode()
		if img == nil {
			continue
		}
		if look.alpha < 255 {
			for i := 3; i < len(img.Pix); i += 4 {
				img.Pix[i] = uint8(int(img.Pix[i]) * look.alpha / 255)
			}
		}
		if look.isNine {
			t = &uiTexture{data: t.data, read: t.read, tga: t.tga, rank: t.rank, pack: t.pack, nine: look.nine, isNine: true, game: t.game, base: t.base}
		}
		if t.isNine || uniform(img) {
			if ni := ab.nine(img, t); ni != nil {
				sa.at.nine[key] = ni
				for _, c := range ni.mid {
					if c.A != 0 {
						alphas[c.A] = true
					}
				}
			}
			continue
		}
		var sizes [][2]int
		for sz := range seen[key] {
			if sz[0] > 0 && sz[1] > 0 && sz[0] <= 512 && sz[1] <= 256 {
				sizes = append(sizes, sz)
			}
		}
		sort.Slice(sizes, func(i, j int) bool {
			return sizes[i][1] < sizes[j][1] || sizes[i][1] == sizes[j][1] && sizes[i][0] < sizes[j][0]
		})
		pi := &plainInfo{sw: img.Bounds().Dx(), sh: img.Bounds().Dy(), sizes: map[[2]int][]bandPiece{}}
		for _, sz := range sizes[:min(len(sizes), 32)] {
			pi.sizes[sz] = ab.sharpBands(img, sz[0], sz[1])
		}
		sa.at.plain[key] = pi
	}
	for a := range alphas {
		sa.at.alphas = append(sa.at.alphas, a)
	}
	sort.Slice(sa.at.alphas, func(i, j int) bool { return sa.at.alphas[i] < sa.at.alphas[j] })
	ab.bars(sa.at)
	// Fonts down to the whole sidebar below a line.
	sa.maxDY = max(uiMaxDY, min(sideMaxDY, tall+uiMaxDY))
	// How low the texts stand over every layout, two lines to spare: the letters are in those
	// fonts only (View leaves a sidebar with a text lower still as the game draws it).
	for _, d := range layouts {
		sa.View(d)
	}
	sa.at.PicWants() // drawn here to measure, not by a player
	sa.at.Wants()
	sa.textDY = min(sa.maxDY, max(uiMaxDY, sa.seenText+2*uiRow))
	b.writeSideFonts(ab, sa)
	b.res.Side = sa
}

// sharpBands cuts a picture drawn w x h GUI pixels into glyphs one line tall, with the detail
// the picture has (sharpness): it is as sharp as on Bedrock.
func (ab *atlasBuilder) sharpBands(img *image.NRGBA, w, h int) []bandPiece {
	f := sharpness(img, w, h)
	return ab.cutSharp(resize(img, w*f, h*f), w, h, f)
}

// sharpness is how many picture pixels a GUI pixel gets, each way, in a picture drawn w x h GUI
// pixels: all the picture has, up to 4 (the GUI scale of a big window).
func sharpness(img *image.NRGBA, w, h int) int {
	b := img.Bounds()
	return max(1, min(4, max((b.Dx()+w-1)/w, (b.Dy()+h-1)/h)))
}

// cutSharp cuts a picture of w*f x h*f pixels, drawn w x h GUI pixels, into glyphs one line tall.
func (ab *atlasBuilder) cutSharp(big *image.NRGBA, w, h, f int) []bandPiece {
	if f <= 1 {
		return ab.bands(big)
	}
	var out []bandPiece
	wide := 240 / f // a glyph is at most 256 pixels wide
	for y, i := 0, 0; y < h; y, i = y+uiRow, i+1 {
		for x := 0; x < w; x += wide {
			r := image.Rect(x*f, y*f, min(x+wide, w)*f, min(y+uiRow, h)*f)
			cell := image.NewNRGBA(image.Rect(0, 0, r.Dx(), uiRow*f))
			for yy := 0; yy < r.Dy(); yy++ {
				for xx := 0; xx < r.Dx(); xx++ {
					cell.SetNRGBA(xx, yy, big.NRGBAAt(r.Min.X+xx, r.Min.Y+yy))
				}
			}
			ow := opaqueWidth(cell)
			if ow == 0 {
				continue
			}
			key := string(cell.Pix) + fmt.Sprint(cell.Bounds())
			g, ok := ab.byHash[key]
			if !ok {
				k := [2]int{cell.Bounds().Dx(), cell.Bounds().Dy()}
				u := &uiGlyph{img: cell, r: ab.rune()}
				ab.glyphs[k] = append(ab.glyphs[k], u)
				g = glyphRef{u.r, int(0.5+float64(float32(ow)*(float32(uiRow)/float32(uiRow*f)))) + 1}
				ab.byHash[key] = g
			}
			out = append(out, bandPiece{i, x, g})
		}
	}
	return out
}

// writeSideFonts writes the sidebar's sheets and fonts, delta:sb0 .. delta:sb<maxDY>.
func (b *builder) writeSideFonts(ab *atlasBuilder, sa *SideAtlas) {
	sheets := b.writeSheets(ab, sa.at, "ui/side")
	adv := map[string]float64{" ": 4}
	for i := 0; i < 10; i++ {
		adv[string(rune(spaceBase+i))] = float64(int(1) << i)
		adv[string(rune(spaceBase+16+i))] = -float64(int(1) << i)
	}
	lo, hi := rune(math.MaxInt32), rune(0)
	for _, s := range sheets {
		for _, row := range s.chars {
			for _, r := range row {
				if r != 0 {
					lo, hi = min(lo, r), max(hi, r)
				}
			}
		}
	}
	// A sheet set past the basic plane (no sidebar comes near) stays in the letters' fonts.
	text := sa.maxDY
	if lo <= hi && hi <= 0xFFFF {
		sa.first, sa.span = lo, hi-lo+1
		text = sa.textDY
	}
	sa.textDY = text
	space := map[string]any{"type": "space", "advances": adv}
	for dy := 0; dy <= text; dy++ {
		ps := []any{space}
		for i, f := range []string{"minecraft:font/ascii.png", "minecraft:font/nonlatin_european.png"} {
			ps = append(ps, map[string]any{"type": "bitmap", "file": f, "height": 8, "ascent": 7 - dy, "chars": uiFontRows[i]})
		}
		if sa.span == 0 {
			for _, s := range sheets {
				ps = append(ps, map[string]any{"type": "bitmap", "file": s.file, "height": s.height, "ascent": 7 - dy, "chars": s.chars})
			}
		}
		if dy == 0 {
			ps = append(ps, map[string]any{"type": "reference", "id": "minecraft:include/unifont"})
		}
		b.json("assets/"+Namespace+"/font/sb"+strconv.Itoa(dy)+".json", map[string]any{"providers": ps})
	}
	if sa.span == 0 {
		return
	}
	per, _ := planeSlots(int(sa.span), sidePictureDYs)
	for from := 0; from <= sa.maxDY; from += per {
		ps := []any{space}
		name := ""
		for dy := from; dy < from+per && dy <= sa.maxDY; dy++ {
			for _, s := range sheets {
				chars := make([]string, len(s.chars))
				for i, row := range s.chars {
					chars[i] = strings.Map(func(r rune) rune {
						if r != 0 {
							name, r = sa.picture(r, dy)
						}
						return r
					}, row)
				}
				ps = append(ps, map[string]any{"type": "bitmap", "file": s.file, "height": s.height, "ascent": 7 - dy, "chars": chars})
			}
		}
		b.json("assets/"+Namespace+"/font/"+strings.TrimPrefix(name, Namespace+":")+".json", map[string]any{"providers": ps})
	}
}

// ---- drawing ----

// View draws the sidebar for an objective, nil when the pack leaves the game's as it is or a part
// of it cannot be drawn (why says which, "" for the first).
func (a *SideAtlas) View(d *SideData) (v *SideView, why string) {
	if len(d.Lines) > SideMaxLines {
		d = &SideData{Title: d.Title, Lines: d.Lines[:SideMaxLines]}
	}
	dl, ok := a.sideLib().layoutSide(d, false)
	if !ok {
		return nil, strings.Join(dl.Missing, ", ")
	}
	if game := a.gameLib(); game != nil {
		if g, ok := game.layoutSide(d, false); ok && reflect.DeepEqual(g, dl) {
			return nil, ""
		}
	}
	for _, im := range dl.Images {
		// A stretched picture has glyphs at the sizes seen when the pack was converted.
		if pi := a.at.plain[im.Tex]; pi != nil && im.W > 0 && im.H > 0 {
			if _, ok := pi.sizes[[2]int{im.W, im.H}]; !ok {
				return nil, fmt.Sprintf("%s at %dx%d", im.Tex, im.W, im.H)
			}
		}
	}
	right := uiCanvasW - (dl.X0 + dl.W)
	if abs(right) > sideReach {
		right = 0
	}
	mid := 2*dl.Y0 + dl.H - uiCanvasH // twice how far the middle is below the screen's
	if abs(mid) > 2*sideReach {
		mid = 0
	}
	top := (mid - dl.H) >> 1 // from the screen's middle
	bottom := top + dl.H
	n := min(SideMaxLines, max(0, (-top-uiRow+5)/6, (bottom+2)/3))
	shift := top + 6*n + uiRow // the sidebar's top below the title line's
	if shift < 0 {
		return nil, "too tall"
	}
	for i := range dl.Images {
		dl.Images[i].move(0, shift)
	}
	for i := range dl.Texts {
		dl.Texts[i].Y += shift + 1 // Bedrock's letters stand a pixel lower in their line than Java's
	}
	c := &Compiled{}
	all := a.at.emits(dl, c)
	if len(c.Missing) > 0 {
		return nil, strings.Join(c.Missing, ", ")
	}
	rows := n + 1
	for _, e := range all {
		rows = max(rows, e.bottom+1)
	}
	resolveLines(all, rows, a.maxDY)
	// Java draws every line as a text of its own and puts the glyphs of lines that do not touch
	// in one batch, by sheet: what overlaps must be on one line (resolveLines).
	for i, e := range all {
		for _, o := range all[i+1:] {
			if e.line != o.line && min(e.line, n) != min(o.line, n) && e.overlapsX(o) && e.overlapsY(o) {
				return nil, fmt.Sprintf("glyphs of two lines overlap: %d/%d/%d/%q/%d %d/%d/%d/%q/%d", e.line, e.row, e.dy, e.text, e.h, o.line, o.row, o.dy, o.text, o.h)
			}
		}
	}
	byLine := make([][]*uiEmit, n+1)
	for _, e := range all {
		if e.line > n {
			if e.font != "" {
				return nil, "a symbol below the last line"
			}
			e.line = n
		}
		if e.drawDY() > a.maxDY {
			return nil, "too tall"
		}
		if e.isText && e.font == "" {
			if a.textDY == 0 {
				a.seenText = max(a.seenText, e.drawDY())
			} else if e.drawDY() > a.textDY {
				return nil, "too tall"
			}
		}
		byLine[e.line] = append(byLine[e.line], e)
	}
	v = &SideView{W: dl.W, H: dl.H}
	for row, es := range byLine {
		sort.SliceStable(es, func(i, j int) bool { return es[i].order < es[j].order })
		runs := a.sideRuns(es, -1-right-dl.W)
		if row == 0 {
			v.Title = runs
		} else {
			v.Lines = append(v.Lines, runs)
		}
	}
	return v, ""
}

// sideRuns builds a line of the sidebar whose glyphs' 0 is at left from where the client starts
// it.
func (a *SideAtlas) sideRuns(es []*uiEmit, left int) []DrawRun {
	var out []DrawRun
	push := func(r DrawRun) {
		if n := len(out); n > 0 {
			p := &out[n-1]
			if p.Font == r.Font && p.Color == r.Color && p.Bold == r.Bold && p.Italic == r.Italic && p.Shadow == r.Shadow {
				p.Text += r.Text
				return
			}
		}
		out = append(out, r)
	}
	cursor := 0
	move := func(to int) {
		if to == cursor {
			return
		}
		if k := len(out); k > 0 && !out[k-1].Bold {
			out[k-1].Text += spaces(to - cursor)
		} else {
			push(DrawRun{Text: spaces(to - cursor), Font: SideFont(0), Color: 0xFFFFFF, Click: -1})
		}
		cursor = to
	}
	for _, e := range es {
		move(left + e.x)
		font := SideFont(e.drawDY())
		if e.font != "" {
			font = SideFont(0)
		}
		text := e.text
		if a.span > 0 && !e.isText && e.font == "" {
			text = strings.Map(func(r rune) rune {
				if r >= a.first && r < a.first+a.span {
					font, r = a.picture(r, e.drawDY())
				}
				return r
			}, text)
		}
		push(DrawRun{Text: text, Font: font, Color: e.color, Bold: e.bold, Italic: e.italic, Shadow: e.shadow, Click: -1})
		cursor += e.advance
	}
	move(SideWidth)
	return out
}

// gameSideLib is the game's own sidebar controls.
func gameSideLib(gameUI *Source) *uiLib {
	g := loadUILibOn(gameUI, nil)
	g.side = []any{map[string]any{"sidebar@" + sideControl: map[string]any{}}}
	l := &uiLib{defs: map[string]map[string]any{}, keys: g.keys, ns: g.ns, textures: g.textures, game: g.game, vars: g.vars, side: g.side}
	for k, d := range g.defs {
		if strings.HasPrefix(k, "scoreboard.") {
			l.defs[k] = d
		}
	}
	return l
}

func (a *SideAtlas) sideLib() *uiLib {
	if a.lib == nil {
		return a.at.uiLib()
	}
	return a.lib
}

func (a *SideAtlas) gameLib() *uiLib {
	if a.gameOnce != nil {
		a.gameOnce.Do(func() { a.game = a.gameFn() })
	}
	return a.game
}
