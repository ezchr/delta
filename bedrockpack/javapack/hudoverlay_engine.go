package javapack

import (
	"math"
	"strconv"
	"strings"

	"github.com/ezchr/delta/bedrockpack/jsonui"
)

// The HUD overlay on the JSON UI engine. The packs' hud_screen is built as the client builds it
// (the game's screen, the packs' changes, modifications, path elements, $variables from every
// file, factories), and the controls the packs add to it are the overlay's elements:
//
//   - where each one is: the screen laid out at two sizes; a control's place and size are a part
//     of the screen's size plus pixels (lin), read from the two layouts;
//   - what each one shows, and whether: the engine again, at the bridge, with the title, subtitle
//     and action bar the server sent (HudView.Overlay): the labels' texts and the controls'
//     visibility after the packs' bindings ran.
//
// A control the packs add is one the game's own HUD does not have (by its path in the tree).
// Controls hidden while the overlay is laid out are laid out shown: a stack panel keeps room for
// a hidden child (Bedrock gives it none).

const (
	hudLayoutW1, hudLayoutH1 = 640.0, 360.0
	hudLayoutW2, hudLayoutH2 = 1280.0, 720.0
)

// hudKeyed lists a tree's controls in walk order with keys that tell controls of the same path
// apart (path#n).
func hudKeyed(root *jsonui.Control) ([]*jsonui.Control, []string) {
	var cs []*jsonui.Control
	var keys []string
	seen := map[string]int{}
	root.Walk(func(c *jsonui.Control) {
		p := c.Path()
		n := seen[p]
		seen[p] = n + 1
		cs = append(cs, c)
		keys = append(keys, p+"#"+strconv.Itoa(n))
	})
	return cs, keys
}

// hudScreen builds the HUD on the engine from defs, at w x h, its bindings run with globals.
func hudScreen(lib *uiLib, defs *jsonui.Defs, w, h float64, globals map[string]any) *jsonui.Screen {
	s := jsonui.NewScreen(defs, jsonui.NewForm(map[string]any{"type": "form"}), w, h)
	s.Data = jsonui.Data{Global: func(name string) (any, bool) {
		v, ok := globals[name]
		return v, ok
	}}
	s.Layout = &jsonui.Layout{Fonts: jsonui.Fonts{Default: engineFont{textNormal, 1}, GUIScale: 3, LineH: float64(sizedLineHeight(textNormal))},
		Textures: engineTextures{lib}}
	if s.Build("hud.hud_screen") != nil {
		return nil
	}
	s.Run(6)
	return s
}

// gameHudKeys are the keys of the game's own HUD's controls.
func gameHudKeys(game *Source) map[string]bool {
	glib := loadUILibOn(game, nil)
	gdefs, _ := glib.engineDefs()
	gs := hudScreen(glib, gdefs, hudLayoutW1, hudLayoutH1, map[string]any{})
	out := map[string]bool{}
	if gs == nil {
		return out
	}
	_, keys := hudKeyed(gs.Root)
	for _, k := range keys {
		out[k] = true
	}
	return out
}

// hudOverlayEngine builds the overlay on the engine; false when it cannot (no game pack, or the
// packs add nothing to the HUD).
func (b *builder) hudOverlayEngine() bool {
	if b.hudOverlayPerlin() {
		return true
	}
	game := b.in.GameUI
	if game == nil || !packsChangeHud(b.in.Packs) {
		return false
	}
	lib := loadUILibOn(game, b.in.Packs)
	defs, _ := lib.engineDefs()
	s := hudScreen(lib, defs, hudLayoutW1, hudLayoutH1, map[string]any{})
	if s == nil {
		return false
	}
	vanilla := gameHudKeys(game)
	cs, keys := hudKeyed(s.Root)
	own := map[*jsonui.Control]string{}
	for i, c := range cs {
		if !vanilla[keys[i]] && hudDraws(c) && !c.IsTemplate && !hudReadsScoreboard(c) {
			own[c] = keys[i]
		}
	}
	if len(own) == 0 {
		return false
	}
	// Laid out shown, at both sizes.
	for c := range own {
		for p := c; p != nil; p = p.Parent {
			if !p.Visible {
				p.Visible = true
			}
		}
	}
	rect1 := map[*jsonui.Control][4]float64{}
	s.Layout.Solve(s)
	for c := range own {
		rect1[c] = c.Rect
	}
	s.Size = [2]float64{hudLayoutW2, hudLayoutH2}
	s.Layout.Solve(s)
	rect2 := map[*jsonui.Control][4]float64{}
	for c := range own {
		rect2[c] = c.Rect
	}
	ui := &hudUI{b: b, defs: map[string]map[string]any{}, bases: map[string]string{}, ov: &HudOverlay{Engine: true, eng: b.res.hud}, panels: map[string]bool{}, vars: map[string][]string{}}
	ui.engineElems(cs, own, rect1, rect2)
	if len(ui.ov.Elems) == 0 {
		return false
	}
	ui.finish()
	return true
}

// engineElems adds the overlay's elements: the controls own lists (by key), placed from their
// boxes at the two layout sizes (rect1 at hudLayoutW1 x hudLayoutH1, rect2 at the other).
func (ui *hudUI) engineElems(cs []*jsonui.Control, own map[*jsonui.Control]string, rect1, rect2 map[*jsonui.Control][4]float64) {
	fit := func(a, b float64, ax int) lin {
		d := [2]float64{hudLayoutW2 - hudLayoutW1, hudLayoutH2 - hudLayoutH1}[ax]
		size1 := [2]float64{hudLayoutW1, hudLayoutH1}[ax]
		k := (b - a) / d
		if math.Abs(k) < 1e-9 {
			k = 0
		}
		return lin{k, a - k*size1}
	}
	for _, c := range cs {
		key, ok := own[c]
		if !ok || (len(ui.ov.Elems)-ui.items >= hudMaxElems && !hudIsItem(c)) {
			continue
		}
		r1, r2 := rect1[c], rect2[c]
		x, y := fit(r1[0], r2[0], 0), fit(r1[1], r2[1], 1)
		w, h := fit(r1[2], r2[2], 0), fit(r1[3], r2[3], 1)
		layer := 0.0
		for p := c; p != nil; p = p.Parent {
			layer += p.Layer
		}
		n := len(ui.ov.Elems)
		switch c.Type {
		case "custom":
			ui.item(c, x, y, w, h, layer)
		case "image":
			tex := jsonui.TexturePath(c)
			if t, _ := c.Props["texture"].(string); strings.HasPrefix(t, "#") {
				ui.report(c.Name, "picture whose texture a binding gives is not drawn")
				continue
			}
			node := map[string]any{"texture": tex, "uv": c.Props["uv"], "uv_size": c.Props["uv_size"], "alpha": c.Alpha}
			for _, k := range []string{"nineslice_size", "tiled", "clip_ratio", "keep_ratio", "fill"} {
				if v, ok := c.Props[k]; ok {
					node[k] = v
				}
			}
			ww, hh := w, h
			ui.image(c.Name, node, nil, x, y, &ww, &hh, false, [2]float64{}, nil, layer)
		case "label":
			node := map[string]any{"text": "-", "shadow": c.Props["shadow"], "font_scale_factor": jsonui.FontScale(c),
				"text_alignment": jsonui.TextProp(c, "text_alignment"), "alpha": c.Alpha}
			col := jsonui.LabelColor(c)
			node["color"] = []any{float64(col[0]) / 255, float64(col[1]) / 255, float64(col[2]) / 255}
			if ft := jsonui.TextProp(c, "font_type"); ft != nil {
				node["font_type"] = ft
			}
			// A label as wide (high) as its text: placed by its anchor point, which does not
			// move with the text; else by its box and alignment.
			wAuto, hAuto := hudAutoSize(c, 0), hudAutoSize(c, 1)
			to := [2]float64{0.5, 0.5}
			if a, ok := anchorFrac[c.PropStr("anchor_to")]; ok {
				to = a
			}
			px, py := x.add(w.mul(to[0])), y.add(h.mul(to[1]))
			ui.label(c.Name, node, nil, px, py, w, h, wAuto, hAuto, to, nil, layer)
		}
		if len(ui.ov.Elems) > n {
			for i := n; i < len(ui.ov.Elems); i++ { // a picture's tiles
				e := &ui.ov.Elems[i]
				e.Path, e.Text, e.Prop = key, "", ""
			}
		}
	}
}

// hudAutoSize reports whether a label's size on an axis follows its text.
func hudAutoSize(c *jsonui.Control, ax int) bool {
	sz, ok := c.Props["size"].([]any)
	if !ok || len(sz) != 2 {
		return true
	}
	s, isStr := sz[ax].(string)
	if !isStr {
		return false
	}
	s = strings.ReplaceAll(s, " ", "")
	return s == "default" || strings.HasPrefix(s, "100%c") || strings.HasPrefix(s, "100%sm")
}

// HudVal is what an overlay element shows: false when hidden.
type HudVal struct {
	Shown bool
	Text  string
}

// Overlay is what the packs' HUD controls show with these globals (by element path).
func (v *HudView) Overlay(g HudGlobals) map[string]HudVal {
	return v.overlay(g, true)
}

// overlay is Overlay; helper: an overlay built on the layout helper's HUD (its keys are the
// helper's), else one built on the Go engine.
func (v *HudView) overlay(g HudGlobals, helper bool) map[string]HudVal {
	if v == nil {
		return nil
	}
	if v.sources != nil {
		v.once.Do(func() {
			packs, game := v.sources()
			v.off = !v.build(packs, game)
			v.ready.Store(!v.off)
		})
	}
	if v.off || !v.built {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	key := strconv.FormatBool(helper) + "\x00" + g["#hud_title_text_string"] + "\x00" + g["#hud_subtitle_text_string"] + "\x00" + g["#hud_actionbar_text_string"] + "\x00" + g["#tip_text"]
	if r, ok := v.ovCache[key]; ok {
		return r
	}
	if helper && v.plib != nil {
		if out, ok := v.perlinOverlay(g); ok {
			if v.ovCache == nil || len(v.ovCache) > 256 {
				v.ovCache = map[string]map[string]HudVal{}
			}
			v.ovCache[key] = out
			return out
		}
		v.plib = nil
	}
	for _, n := range []string{"#hud_title_text_string", "#hud_subtitle_text_string", "#hud_actionbar_text_string"} {
		v.vals[n] = g[n]
	}
	s := v.goScreen()
	if s == nil {
		return nil
	}
	s.InputEvent()
	s.Run(6)
	cs, keys := hudKeyed(s.Root)
	out := make(map[string]HudVal, len(cs))
	for i, c := range cs {
		if !hudDraws(c) {
			continue
		}
		hv := HudVal{Shown: shownChain(c) && jsonui.EffAlpha(c) > 0}
		if c.Type == "label" {
			hv.Text = s.LabelText(c)
		}
		out[keys[i]] = hv
	}
	if v.ovCache == nil || len(v.ovCache) > 256 {
		v.ovCache = map[string]map[string]HudVal{}
	}
	v.ovCache[key] = out
	return out
}

// hudReadsScoreboard reports whether a control or one it is in reads the scoreboard: the
// sidebar's controls, which Java's sidebar shows (uidraw_side.go), not the overlay.
func hudReadsScoreboard(c *jsonui.Control) bool {
	for p := c; p != nil; p = p.Parent {
		for _, l := range p.Bindings {
			for _, b := range l {
				for _, s := range []string{b.Name, b.Override, b.Coll, b.SrcProp, b.Target} {
					if sideBinding.MatchString(s) || strings.Contains(s, "scoreboard") {
						return true
					}
				}
			}
		}
	}
	return false
}
