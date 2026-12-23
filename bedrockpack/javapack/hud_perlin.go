package javapack

import (
	"strings"

	"github.com/ezchr/delta/bedrockpack/jsonui"
)

// The HUD on Perlin's jsonui (delta-jsonui, see uidraw_perlin.go): the packs' hud.hud_screen laid
// out by the helper with the title, subtitle and action bar text the server sent, its laid-out
// control tree read back as the Go engine's controls. It answers what HudView answers (whether the
// client shows a text, what each overlay control shows) and gives the overlay's elements their
// places. Animations are not played through: the frame is read once the screen's entrance fade
// is over (hudSettle). Without the helper or the game's
// UI pack, the Go engine (hudengine.go, hudoverlay_engine.go) does it.

// perlinHudLib is the library the HUD is laid out with on the helper; nil without the helper or
// the game's pack.
func perlinHudLib(game *Source, packs []*Source) *uiLib {
	if game == nil {
		return nil
	}
	if path, _ := perlinFind(); path == "" {
		return nil
	}
	return &uiLib{gameSrc: game, packSrc: packs} // the helper reads the packs itself
}

// perlinHud lays the HUD out at w x h with the globals and factories given (showAll: every
// control laid out shown). ok is false when the helper failed.
func (lib *uiLib) perlinHud(globals, factories map[string]any, showAll bool, w, h float64) (*jsonui.Control, perlinHudInfo, bool) {
	return lib.perlinHudAt(globals, factories, showAll, w, h, hudSettle)
}

// perlinHudAt is perlinHud with the HUD's animations run for time seconds.
func (lib *uiLib) perlinHudAt(globals, factories map[string]any, showAll bool, w, h, time float64) (*jsonui.Control, perlinHudInfo, bool) {
	path, fonts := perlinFind()
	if path == "" || lib.gameSrc == nil {
		return nil, perlinHudInfo{}, false
	}
	packs, err := lib.perlinPacks(fonts)
	if err != nil {
		perlinWarn("hudpacks:"+err.Error(), "writing the packs out failed, the HUD uses the Go engine: "+err.Error())
		return nil, perlinHudInfo{}, false
	}
	if factories == nil {
		factories = map[string]any{}
	}
	// Both of the HUD's text factories are given every time: a factory not given keeps what the
	// last request made.
	for _, f := range []string{"hud_title_text_factory", "hud_actionbar_text_factory", "hud_tip_text_factory"} {
		if _, ok := factories[f]; !ok {
			factories[f] = []any{}
		}
	}
	// A new screen each time, settled for hudSettle seconds: the screen's entrance fade is over
	// and a title is in its stay time (a static frame; the title's fade-out is not played).
	req := map[string]any{"op": "layout", "ref": "hud.hud_screen", "w": w, "h": h, "scale": 1, "time": time,
		"fresh": true, "defer_hidden": false, "globals": globals, "factories": factories, "show_all": showAll}
	var fr perlinFrame
	for try := 0; ; try++ {
		p, err := perlinProcFor(path, packs)
		if err == nil {
			p.mu.Lock()
			err = p.call(req, &fr)
			if err != nil {
				p.stop()
			}
			p.mu.Unlock()
		}
		if err == nil {
			break
		}
		if try == 1 {
			perlinWarn("hud:"+err.Error(), "HUD layout failed: "+err.Error())
			return nil, perlinHudInfo{}, false
		}
	}
	if !fr.OK || len(fr.Controls) == 0 {
		perlinWarn("hudlayout:"+fr.Error, "HUD layout failed, the Go engine lays it out: "+fr.Error)
		return nil, perlinHudInfo{}, false
	}
	cs, labels := perlinControls(fr.Controls, 1)
	paths := make(map[*jsonui.Control]string, len(cs))
	for i, c := range cs {
		paths[c] = fr.Controls[i].Path
	}
	return cs[0], perlinHudInfo{labels, paths}, true
}

// perlinHudInfo is what the helper says of the controls besides the Go engine's fields: the
// labels' texts and the instance paths (a factory's controls are under "factory:<name>:").
type perlinHudInfo struct {
	labels map[*jsonui.Control]perlinLabel
	paths  map[*jsonui.Control]string
}

// hudSettle is how long (seconds) the HUD's animations run before the frame is read.
const hudSettle = 2

// perlinHudGlobals are the globals the HUD is laid out with: the server's texts, and the HUD shown
// (the game's root_panel binds #hud_visible and #hud_alpha).
func perlinHudGlobals(title, subtitle, bar string) map[string]any {
	return map[string]any{"#hud_title_text_string": title, "#hud_subtitle_text_string": subtitle,
		"#hud_actionbar_text_string": bar, "#hud_visible": true, "#hud_alpha": 1.0, "#hud_propagate_alpha": true}
}

// perlinShown is HudView.eval on the helper: the title (subtitle, action bar) factory's controls
// made as the HUD's controller makes them, and the labels of theirs that are shown.
func (v *HudView) perlinShown(kind, text string) (hudShown, bool) {
	var g map[string]any
	factory, id := "hud_title_text_factory", "hud_title_text"
	vars := map[string]any{}
	switch kind {
	case HudTitle:
		g = perlinHudGlobals(text, "", "")
	case HudSubtitle:
		g = perlinHudGlobals("", text, "")
		vars["$subtitle_initially_visible"] = true
	default:
		g = perlinHudGlobals("", "", text)
		factory, id = "hud_actionbar_text_factory", "hud_actionbar_text"
		vars["$actionbar_text"] = text
	}
	root, info, ok := v.plib.perlinHud(g, map[string]any{factory: []any{map[string]any{"id": id, "vars": vars}}}, false, hudLayoutW1, hudLayoutH1)
	if !ok {
		return hudShown{}, false
	}
	var parts []string
	mark := "factory:" + factory + ":"
	root.Walk(func(c *jsonui.Control) {
		if c.Type != "label" || jsonui.EffAlpha(c) <= 0 || !strings.Contains(info.paths[c], mark) {
			return
		}
		if t := info.labels[c].text; visibleText(t) {
			parts = append(parts, t)
		}
	})
	if len(parts) == 0 {
		return hudShown{}, true
	}
	return hudShown{true, strings.Join(parts, "\n")}, true
}

// perlinOverlay is HudView.Overlay on the helper: what each control shows (by key) with the
// server's texts. A control the helper did not lay out is hidden.
func (v *HudView) perlinOverlay(g HudGlobals) (map[string]HudVal, bool) {
	tip := g["#tip_text"]
	rest := HudGlobals{}
	for k, t := range g {
		if k != "#tip_text" {
			rest[k] = t
		}
	}
	out := map[string]HudVal{}
	if !v.perlinVals(out, rest, hudSettle, false) || tip != "" && !v.perlinVals(out, HudGlobals{"#tip_text": tip}, hudTipAt, true) {
		return nil, false
	}
	return out, true
}

// perlinVals adds what the controls show with g after at seconds to out (tip: the tip's only).
func (v *HudView) perlinVals(out map[string]HudVal, g HudGlobals, at float64, tip bool) bool {
	vals, made := factoryGlobals(g)
	root, info, ok := v.plib.perlinHudAt(vals, made, false, hudLayoutW1, hudLayoutH1, at)
	if !ok {
		return false
	}
	cs, keys := hudKeyed(root)
	for i, c := range cs {
		if !hudDraws(c) || tip && inHudFactory(info.paths[c]) != HudTip {
			continue
		}
		hv := HudVal{Shown: jsonui.EffAlpha(c) > 0}
		if c.Type == "label" {
			hv.Text = info.labels[c].text
		}
		out[keys[i]] = hv
	}
	return true
}

// hudOverlayPerlin builds the overlay's elements from the helper's HUD: the controls the packs
// add (keys the game's own HUD has not), laid out shown at two sizes; false when it cannot.
func (b *builder) hudOverlayPerlin() bool {
	game := b.in.GameUI
	lib := perlinHudLib(game, b.in.Packs)
	if lib == nil || !packsChangeHud(b.in.Packs) {
		return false
	}
	g := perlinHudGlobals("", "", "")
	root1, _, ok1 := lib.perlinHud(g, nil, true, hudLayoutW1, hudLayoutH1)
	root2, _, ok2 := lib.perlinHud(g, nil, true, hudLayoutW2, hudLayoutH2)
	groot, _, ok3 := loadUILibOn(game, nil).perlinHud(g, nil, true, hudLayoutW1, hudLayoutH1)
	if !ok1 || !ok2 || !ok3 {
		return false
	}
	_, gkeys := hudKeyed(groot)
	vanilla := map[string]bool{}
	for _, k := range gkeys {
		vanilla[k] = true
	}
	cs2, keys2 := hudKeyed(root2)
	at2 := map[string]*jsonui.Control{}
	for i, c := range cs2 {
		at2[keys2[i]] = c
	}
	cs, keys := hudKeyed(root1)
	own := map[*jsonui.Control]string{}
	rect1, rect2 := map[*jsonui.Control][4]float64{}, map[*jsonui.Control][4]float64{}
	for i, c := range cs {
		c2 := at2[keys[i]]
		if vanilla[keys[i]] || c2 == nil || !hudDraws(c) || perlinReadsScoreboard(c) {
			continue
		}
		own[c], rect1[c], rect2[c] = keys[i], c.Rect, c2.Rect
	}
	if len(own) > 0 {
		lib.hudItemPlaces(g, own, rect1, rect2)
	}
	ui := &hudUI{b: b, defs: map[string]map[string]any{}, bases: map[string]string{}, ov: &HudOverlay{Engine: true, eng: b.res.hud, wants: &hudWants{}}, panels: map[string]bool{}, vars: map[string][]string{}}
	ui.engineElems(cs, own, rect1, rect2)
	b.hudFactoryElems(ui, lib)
	if len(ui.ov.Elems) == 0 {
		return false
	}
	ui.ov.Perlin = true
	ui.finish()
	return true
}

// perlinReadsScoreboard reports whether a control of the helper's tree or one it is in shows the
// scoreboard (its bound properties or its name): the sidebar's controls stay Java's sidebar.
func perlinReadsScoreboard(c *jsonui.Control) bool {
	for p := c; p != nil; p = p.Parent {
		if strings.Contains(p.Name, "scoreboard") || strings.Contains(p.Name, "sidebar") {
			return true
		}
		for k := range p.Bag {
			if sideBinding.MatchString(k) || strings.Contains(k, "scoreboard") {
				return true
			}
		}
	}
	return false
}

// hudItemPlaces places the items that are shown with no text of the server's where the HUD has
// them then: laid out all shown, a stack keeps room for the hidden controls beside them.
func (lib *uiLib) hudItemPlaces(g map[string]any, own map[*jsonui.Control]string, rects ...map[*jsonui.Control][4]float64) {
	items := map[string]*jsonui.Control{}
	for c, k := range own {
		if hudIsItem(c) && hudItemName(c) != "" {
			items[k] = c
		}
	}
	if len(items) == 0 {
		return
	}
	at := make([]map[string][4]float64, 2)
	for i, sz := range [][2]float64{{hudLayoutW1, hudLayoutH1}, {hudLayoutW2, hudLayoutH2}} {
		root, _, ok := lib.perlinHud(g, nil, false, sz[0], sz[1])
		if !ok {
			return
		}
		at[i] = map[string][4]float64{}
		cs, keys := hudKeyed(root)
		for j, c := range cs {
			if items[keys[j]] != nil && jsonui.EffAlpha(c) > 0 {
				at[i][keys[j]] = c.Rect
			}
		}
	}
	for k, c := range items {
		r1, ok1 := at[0][k]
		r2, ok2 := at[1][k]
		if ok1 && ok2 {
			rects[0][c], rects[1][c] = r1, r2
		}
	}
}
