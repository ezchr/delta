package javapack

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	_ "image/png"
	"math"
	"strconv"
	"strings"

	"github.com/ezchr/delta/bedrockpack/jsonui"
)

// Drawn form screens on the JSON UI engine (bedrockpack/jsonui): the screen is built, bound and
// laid out the way the client does it, then its controls become the instances the output step
// draws (emit): pictures and texts, with Java's own fonts and pictures, and the click areas of
// buttons, toggles, sliders and text boxes. What Java needs on top of the client stays here: the
// bridge's toggle states and scroll offsets, a custom form's values now, item renderers, the
// game's own form left out, and the screen scaled to Java's GUI.

// engineFont measures with the Java client's glyph widths at the text size the screen is drawn
// with (ts), in layout units (drawn pixels / scale): what is measured is what Java draws.
type engineFont struct {
	ts    int
	scale float64
}

func (f engineFont) Advance(r rune, uni bool) float64 {
	return float64(runeAdvance(r, false, f.ts)) / f.scale
}
func (engineFont) NeedsUnicode(string) bool { return false }

// sourcePack makes a Source a pack of the engine.
type sourcePack struct{ s *Source }

func (p sourcePack) File(name string) ([]byte, bool) { return p.s.File(name) }

// mapPack is a pack of files in memory.
type mapPack map[string][]byte

func (p mapPack) File(name string) ([]byte, bool) { b, ok := p[strings.ToLower(name)]; return b, ok }

// engineTextures gives the packs' picture sizes.
type engineTextures struct{ lib *uiLib }

func (t engineTextures) Size(path string) (int, int, bool) {
	tex := t.lib.textures[strings.ToLower(trimPicExt(path))]
	if tex == nil {
		return 0, 0, false
	}
	tex.once.Do(func() {
		b := tex.bytes()
		if tex.tga {
			if len(b) >= 18 {
				tex.w, tex.h = int(binary.LittleEndian.Uint16(b[12:])), int(binary.LittleEndian.Uint16(b[14:]))
			}
		} else if c, _, err := image.DecodeConfig(bytes.NewReader(b)); err == nil {
			tex.w, tex.h = c.Width, c.Height
		}
	})
	return tex.w, tex.h, tex.w > 0 && tex.h > 0
}

// engineDefs are the packs' definitions for the engine, over the part of the game's
// server_form.json packs hook (when the game's pack is not given) and the game's pack. game is
// the number of packs at the bottom that are the game's.
func (lib *uiLib) engineDefs() (*jsonui.Defs, int) {
	if lib.jdefs != nil {
		return lib.jdefs, lib.jgame
	}
	sf := map[string]any{"namespace": "server_form"}
	for k, v := range uiGameServerForm {
		sf[k] = v
	}
	b, _ := json.Marshal(sf)
	base := mapPack{"ui/_ui_defs.json": []byte(`{"ui_defs":["ui/server_form.json"]}`), "ui/server_form.json": b}
	packs := []jsonui.Pack{base}
	game := 1
	var extra []string
	if lib.gameSrc != nil {
		packs = append(packs, sourcePack{lib.gameSrc})
		game++
	}
	for _, s := range lib.packSrc {
		packs = append(packs, sourcePack{s})
		// A pack's ui files are read even when its _ui_defs.json does not list them.
		for _, n := range s.Files("ui/") {
			if strings.HasSuffix(n, ".json") && !strings.HasSuffix(n, "_ui_defs.json") && !strings.HasSuffix(n, "_global_variables.json") {
				extra = append(extra, n)
			}
		}
	}
	d := jsonui.LoadDefs(packs, extra...)
	d.Fallback = engineFallback
	lib.jdefs, lib.jgame, lib.jpacks = d, game, packs
	return d, game
}

// engineFallback stands in for the game's button, toggle and scrolling panel when the game's pack is not
// given: their looks and content from the variables screens set.
func engineFallback(ref string) map[string]any {
	switch ref {
	case "common.button":
		return map[string]any{"type": "button", "default_control": "default", "hover_control": "hover", "pressed_control": "pressed"}
	case "common.toggle":
		return map[string]any{"type": "toggle", "checked_control": "checked", "unchecked_control": "unchecked",
			"controls": []any{map[string]any{"checked@$checked_control": map[string]any{}},
				map[string]any{"unchecked@$unchecked_control": map[string]any{}}}}
	case "common.scrolling_panel":
		return map[string]any{"type": "scroll_view", "scroll_view_port": "port", "scroll_content": "content",
			"controls": []any{map[string]any{"port": map[string]any{"type": "panel", "clips_children": true,
				"controls": []any{map[string]any{"content@$scrolling_content": map[string]any{"anchor_from": "top_left", "anchor_to": "top_left"}}}}}}}
	}
	return nil
}

// engineForm is the form packet of what the bridge gives a screen.
func engineForm(d *DrawData) map[string]any {
	btns := make([]any, len(d.Buttons))
	for i, b := range d.Buttons {
		m := map[string]any{"text": b.Text}
		if b.Image != "" {
			m["image"] = map[string]any{"type": "path", "data": b.Image}
		}
		btns[i] = m
	}
	f := map[string]any{"type": "form", "title": d.Title, "content": d.Body, "buttons": btns}
	if d.Custom != nil {
		els := make([]any, len(d.Custom))
		for i, e := range d.Custom {
			els[i] = map[string]any{"type": e.Type, "text": e.Text}
		}
		sub := d.Submit
		if sub == "" {
			sub = "Submit"
		}
		f = map[string]any{"type": "custom_form", "title": d.Title, "content": els, "submit": sub}
	}
	return f
}

// elementOf is the custom form element a control belongs to: the index of its ancestor the
// custom_form collection made; -1 outside one.
func elementOf(c *jsonui.Control) int {
	for n := c; n != nil && n.Parent != nil; n = n.Parent {
		if n.Parent.CollName == "custom_form" {
			if n.HasItem && n.ItemIndex >= 0 {
				return n.ItemIndex
			}
			for i, k := range n.Parent.Children {
				if k == n {
					return i
				}
			}
		}
	}
	return -1
}

// itemOf is a control's collection index (0 without a collection item above it).
func itemOf(c *jsonui.Control) int {
	for n := c; n != nil; n = n.Parent {
		if n.HasItem {
			return n.ItemIndex
		}
	}
	return 0
}

func strMap(m map[string]string) map[string]any {
	o := make(map[string]any, len(m))
	for k, v := range m {
		switch v {
		case "true":
			o[k] = true
		case "false":
			o[k] = false
		default:
			if f, err := strconv.ParseFloat(v, 64); err == nil && strings.TrimSpace(v) == v && v != "" && !strings.ContainsAny(v, "eExX") {
				o[k] = f
			} else {
				o[k] = v
			}
		}
	}
	return o
}

// engineScreen builds and settles the screen at sc (the Java layout's scale).
func (lib *uiLib) engineScreen(d *DrawData, sc float64) (*jsonui.Screen, error) {
	defs, _ := lib.engineDefs()
	b := &uiBuild{lib: lib, data: d, elem: -1}
	globals := map[string]any{"#default_visibility": true, "#gamepad_helper_visible": false, "#not_data_bound": true}
	if d.NPC {
		for k, v := range map[string]any{"#dialogtext": d.Body, "#npc_name": d.Title, "#student_view_visible": true,
			"#teacher_view_visible": false, "#student_button_visible": true, "#basic_visible": false, "#advanced_visible": false} {
			globals[k] = v
		}
	}
	data := jsonui.Data{
		Global: func(name string) (any, bool) {
			if strings.HasPrefix(name, "\x00len:") {
				if strings.TrimPrefix(name, "\x00len:") == "student_buttons_collection" {
					return float64(len(d.Buttons)), true
				}
				return nil, false
			}
			v, ok := globals[name]
			return v, ok
		},
		Collection: func(c *jsonui.Control, coll, name string, idx int) (any, bool) {
			if uiButtonCollection(coll) && idx >= 0 && idx < len(d.Buttons) {
				btn := d.Buttons[idx]
				switch name {
				case "#form_button_text", "#student_button_text":
					return btn.Text, true
				case "#form_button_texture":
					return btn.Image, true
				case "#form_button_texture_file_system":
					return "InUserPackage", true
				case "#is_url_button", "#is_url_action":
					return false, true
				}
			}
			if d.Custom == nil {
				return nil, false
			}
			switch coll {
			case "custom_form":
				b.elem = idx
			case "custom_dropdown", "custom_multiselect":
				b.elem = elementOf(c)
			default:
				return nil, false
			}
			vals := b.customCollection(coll, &uiInst{coll: idx})
			b.elem = -1
			if vals == nil {
				return nil, false
			}
			v, ok := strMap(vals)[name]
			return v, ok
		},
		Built: func(c *jsonui.Control) {
			if c.Type != "toggle" && c.Type != "dropdown" {
				return
			}
			key := engineToggleKey(c)
			if v, ok := d.Toggles[key]; ok && key != "" {
				c.Bag["#toggle_state"] = v
			}
		},
	}
	uw, uh := uiCanvasW/sc, uiCanvasH/sc
	s := jsonui.NewScreen(defs, jsonui.NewForm(engineForm(d)), uw, uh)
	s.Data = data
	s.Lang = lib.texts()
	s.DeferHidden = true
	ts := withFace((&uiBuild{scale: sc}).small(), lib.letters)
	s.Layout = &jsonui.Layout{Fonts: jsonui.Fonts{Default: engineFont{ts, sc}, GUIScale: 3, LineH: float64(sizedLineHeight(ts)) / sc},
		Textures: engineTextures{lib}}
	s.AllGridItems = true // the bridge scrolls: every row is laid out, the view cut by emit
	ref := "server_form.third_party_server_screen"
	if d.NPC {
		ref = "npc_interact.npc_screen"
	} else if f := defs.Flat(ref); f == nil || f["controls"] == nil {
		ref = lib.formContent() // the game's screen is not given: its content alone
	}
	if err := s.Build(ref); err != nil {
		return nil, err
	}
	if d.NPC {
		s.Open()
	} else {
		s.OpenForm()
	}
	s.Run(6)
	return s, nil
}

// engineToggleKey is the key the bridge keeps a toggle's state under: its name and index.
func engineToggleKey(c *jsonui.Control) string {
	name, _ := c.Var("$toggle_name").(string)
	if name == "" {
		name, _ = c.Props["toggle_name"].(string)
	}
	if name == "" {
		return ""
	}
	idx := 0
	if f, ok := c.Var("$toggle_group_forced_index").(float64); ok {
		idx = int(f)
	} else if f, ok := c.Props["toggle_group_forced_index"].(float64); ok {
		idx = int(f)
	}
	return name + "#" + strconv.Itoa(idx)
}

// engineLayout lays a form's screen out on the engine (layoutAt's work).
func (lib *uiLib) engineLayout(d *DrawData, scale float64) (*DrawList, bool) {
	rootName := lib.root
	if d.Custom != nil {
		rootName = lib.croot
	}
	if (rootName == "" && !d.NPC) || (d.NPC && lib.npc == nil) {
		return nil, false
	}
	defs, game := lib.engineDefs()
	cv := &engineConv{lib: lib, d: d, defs: defs, game: game, scale: scale, b: &uiBuild{lib: lib, data: d, elem: -1, scale: scale}}
	// The screen drawn: the packs' form control (or content) where the client shows it.
	var top *jsonui.Control
	if ptop, labels, ok := lib.perlinScreen(d, scale, rootName == lib.formContent()); ok {
		// Laid out by Perlin's jsonui (uidraw_perlin.go).
		cv.labels, top = labels, ptop
		if top == nil {
			return &DrawList{Missing: []string{"form control " + rootName + " not shown"}}, false
		}
	} else if s, err := lib.engineScreen(d, scale); err != nil {
		return &DrawList{Missing: []string{err.Error()}}, false
	} else if cv.s = s; d.NPC {
		top = s.Root
	} else {
		s.Root.Walk(func(c *jsonui.Control) {
			if top == nil && c.Visible && lib.norm(c.Ref) == rootName {
				top = c
			}
		})
		if top == nil {
			top = formTop(s)
		}
		if top == nil {
			return &DrawList{Missing: []string{"form control " + rootName + " not shown"}}, false
		}
	}
	root := cv.node(top, cv.isGame(top), nil)
	b := cv.b
	b.missing = append(b.missing, cv.missing...)
	if root == nil || len(b.missing) > 0 {
		return &DrawList{Missing: b.missing}, false
	}
	out := &DrawList{}
	b.emit(root, out, 0, nil)
	if len(out.Images) == 0 {
		return out, false
	}
	uiDropBackdrops(out)
	// Scroll arrows last: a later click area wins where they overlap the rows'.
	var rest, arrows []DrawHit
	for _, h := range out.Hits {
		if h.Button == HitScroll {
			arrows = append(arrows, h)
		} else {
			rest = append(rest, h)
		}
	}
	out.Hits = append(rest, arrows...)
	b.modal = cv.modal
	b.modalTexts = [2]int{}
	if cv.modal != nil {
		b.modalTexts = cv.modalTexts(out)
	}
	b.modalHits(out)
	if !ownPictures(lib, d, out) {
		// Only the game's own dialog parts and the form's own button pictures: the screen looks
		// like the game's form (a pack that lays the vanilla dialog out its way), so Java's own
		// plain dialog, which shows the button pictures too.
		out.Missing = append(out.Missing, "no picture of the pack's own")
		return out, false
	}
	if cv.gameContent && d.Custom == nil {
		out.Missing = append(out.Missing, "game control "+cv.gameRef)
		return out, false
	}
	if cv.gameForm && !uiCovers(out) {
		out.Missing = append(out.Missing, "game control server_form.long_form")
		return out, false
	}
	out.finish()
	return out, true
}

// formTop is the control the form screen shows as the engine built it: what server_form_factory
// made for the form, or the content around it when the factory shares it with other controls.
func formTop(s *jsonui.Screen) *jsonui.Control {
	var top *jsonui.Control
	s.Root.Walk(func(c *jsonui.Control) {
		if top != nil || !c.IsFactory("server_form_factory") {
			return
		}
		for _, k := range c.Children {
			if k.FromFactory && k.Visible {
				top = k
			}
		}
		if p := c.Parent; top != nil && p != nil && len(p.Children) > 1 {
			top = p
		}
	})
	return top
}

type engineConv struct {
	lib         *uiLib
	s           *jsonui.Screen
	d           *DrawData
	defs        *jsonui.Defs
	game        int
	scale       float64
	b           *uiBuild
	missing     []string
	gameForm    bool
	gameContent bool
	modal       *[4]float64
	modalNode   *uiInst
	content     *jsonui.Control
	contentInst *uiInst
	gameRef     string
	barParts    map[*jsonui.Control]bool
	// labels: the labels' texts and lines when Perlin's jsonui laid the screen out (s is nil then).
	labels map[*jsonui.Control]perlinLabel
}

func (cv *engineConv) miss(what string) {
	for _, m := range cv.missing {
		if m == what {
			return
		}
	}
	if len(cv.missing) < 20 {
		cv.missing = append(cv.missing, what)
	}
}

// isGame reports whether a control's definition is the game's (inline ones: where their
// parent's is).
func (cv *engineConv) isGame(c *jsonui.Control) bool {
	if c.Ref == "" {
		return false
	}
	p, ok := cv.defs.FromPack[cv.lib.norm(c.Ref)]
	if !ok {
		p, ok = cv.defs.FromPack[c.Ref]
	}
	return !ok || p < cv.game
}

var engineKnown = map[string]bool{"panel": true, "stack_panel": true, "collection_panel": true, "grid": true, "button": true,
	"input_panel": true, "screen": true, "factory": true, "edit_box": true, "slider_box": true, "tooltip_trigger": true,
	"label": true, "image": true, "custom": true, "toggle": true, "dropdown": true, "scroll_view": true, "slider": true,
	"scrollbar_box": true, "scroll_track": true, "selection_wheel": false}

// node makes the instance of a control and its shown children.
func (cv *engineConv) node(c *jsonui.Control, game bool, clip *[4]float64) *uiInst {
	if c.Ref != "" {
		game = cv.isGame(c)
	}
	sc := cv.scale
	n := &uiInst{name: c.Name, key: c.Path(), d: map[string]any{}, ctl: c, typ: c.Type, props: map[string]string{},
		visible: c.Visible && !c.PriorityHidden, x: c.Rect[0] * sc, y: c.Rect[1] * sc, w: c.Rect[2] * sc, h: c.Rect[3] * sc,
		layer: int(c.Layer), game: game, elem: -1, coll: itemOf(c), clip: clip}
	for k, v := range c.Props {
		n.d[k] = v
	}
	for k, v := range c.Bag {
		n.props[k] = jsonui.Text(v)
	}
	if !n.visible {
		return n
	}
	ref := cv.lib.norm(c.Ref)
	if game && c.Ref != "" && !cv.d.NPC {
		if (ref == "server_form.long_form" || (ref == "server_form.custom_form" && cv.d.Custom == nil)) && cv.lib.isGame(ref) {
			// The game's form: left out, the screen drawn only when the pack covers it.
			cv.gameForm = true
			n.visible = false
			return n
		}
		if strings.HasPrefix(ref, "server_form.") && cv.defs.Has(ref) && cv.d.Custom == nil && ref != "server_form.third_party_server_screen" &&
			ref != "server_form.main_screen_content" {
			cv.gameContent = true
			cv.gameRef = ref
		}
	}
	if cv.d.Custom != nil {
		n.elem = elementOf(c)
	}
	if !engineKnown[c.Type] {
		cv.miss("control type " + c.Type)
		return n
	}
	if col := jsonui.ColorValue(c); col != nil && (c.Type == "label" || c.Type == "image") {
		n.d["color"] = col // a bound #color or a color naming a property, as the client applies it
	}
	switch c.Type {
	case "label":
		if cv.labels != nil {
			lb := cv.labels[c]
			n.d["text"] = lb.text
			// Java draws the label in the text size emit picks for it; the helper's lines (the
			// game's wrapping) are kept when that text is as big as the game's, else emit wraps the
			// text again in Java's text at the label's width.
			if size, same := cv.labelSize(c); same {
				n.lines = lb.lines
				n.lineStep = float64(sizedLineHeight(size)) + jsonui.LinePad(c)*perlinTextScale(cv.scale)*jsonui.FontScale(c)
			} else {
				n.least = len(lb.lines)
			}
		} else {
			n.d["text"] = cv.s.LabelText(c)
			if _, same := cv.labelSize(c); cv.s.Layout != nil && same {
				runs, _, _, _ := cv.s.LabelLines(c)
				base := jsonui.LabelColor(c)
				n.lines = make([]string, 0, len(runs))
				for _, r := range runs {
					n.lines = append(n.lines, jsonui.LineString(r, base))
				}
				n.lineStep = cv.s.LabelLineStep(c) * sc
			}
		}
		for _, k := range []string{"font_type", "font_scale_factor", "text_alignment"} {
			if v := jsonui.TextProp(c, k); v != nil {
				n.d[k] = v
			}
		}
	case "image":
		n.d["texture"] = jsonui.TexturePath(c)
	case "custom":
		if r, _ := c.Props["renderer"].(string); strings.Contains(r, "item_renderer") {
			n.typ = "jk_item"
			for p := c; p != nil; p = p.Parent {
				if v, ok := p.Bag["#item_id_aux"]; ok {
					n.props["#jk_item"] = jsonui.Text(v)
					break
				}
			}
		}
		return n
	case "toggle", "dropdown":
		return cv.toggle(c, n, game, clip)
	case "scroll_view":
		return cv.scroll(c, n, game, clip)
	case "slider":
		n.typ = "jk_slider"
	case "input_panel":
		if cv.d.Open > 0 && n.elem == cv.d.Open-1 && jsonui.Truthy(c.Props["modal"]) {
			n.modal = true
		}
	}
	skip := map[string]bool{}
	if c.Type == "button" || c.Type == "slider_box" || c.Type == "slider" || c.Type == "tooltip_trigger" {
		def, _ := c.Props["default_control"].(string)
		show := def
		// ButtonComponent::_updateControlVisibility: a disabled button shows its locked control
		// when it has one (the default otherwise); an enabled one its default here.
		if lk, _ := c.Props["locked_control"].(string); lk != "" && c.Type == "button" && !jsonui.Enabled(c) && findKid(c, lk) {
			show = lk
		}
		for _, k := range []string{"default_control", "hover_control", "pressed_control", "locked_control", "indent_control"} {
			if s, ok := c.Props[k].(string); ok && s != "" && s != show {
				skip[s] = true
			}
		}
	}
	if c.Type == "edit_box" {
		// The place holder shows while a custom form's text box is empty only.
		e := cv.b.elemAt(n.elem)
		if e == nil || e.Type != "input" || e.Input != "" {
			skip["place_holder"] = true
		}
	}
	for _, k := range c.Children {
		if skip[k.Name] {
			continue
		}
		if kn := cv.node(k, game, clip); kn != nil {
			n.kids = append(n.kids, kn)
		}
	}
	if n.typ == "jk_slider" {
		cv.placeSlider(n)
	}
	if n.modal {
		cv.modal = &[4]float64{n.x, n.y, n.w, n.h}
		cv.modalNode = n
	}
	return n
}

// labelSize is the text size emit draws a label in, and whether that text is as big as the text
// the layout measured (the label's font scale at the screen's text size): when it is not (a label
// at half size drawn in Java's smallest text), the layout's lines do not fit and emit wraps the
// text again at the label's width.
func (cv *engineConv) labelSize(c *jsonui.Control) (int, bool) {
	size := (&uiBuild{scale: cv.scale}).small()
	if f, ok := jsonui.TextProp(c, "font_scale_factor").(float64); ok && f > 0 && f != 1 {
		switch eff := f * cv.scale; {
		case eff < 0.85:
			size = textSmall
		case eff > 1.15:
			size = textLarge
		default:
			size = textNormal
		}
	}
	drawn := 1.0
	switch size {
	case textSmall:
		drawn = smallText
	case textLarge:
		drawn = largeText
	}
	return withFace(size, cv.lib.letters), math.Abs(jsonui.FontScale(c)*perlinTextScale(cv.scale)-drawn) < 0.05
}

// toggle shows a toggle's checked or unchecked look, by the state the bridge or the form holds.
func (cv *engineConv) toggle(c *jsonui.Control, n *uiInst, game bool, clip *[4]float64) *uiInst {
	n.typ = "jk_toggle"
	key := engineToggleKey(c)
	if key == "" {
		key = n.key
	}
	n.toggle = key
	n.radio = jsonui.Truthy(c.Props["radio_toggle_group"]) || jsonui.Truthy(c.Var("$radio_toggle_group"))
	state := jsonui.Truthy(c.Bag["#toggle_state"])
	if v, ok := cv.d.Toggles[key]; ok {
		state = v
	}
	if on, ok := cv.elemToggle(c, n); ok {
		state = on
	}
	n.props["#toggle_state"] = strconv.FormatBool(state)
	look := map[string]bool{}
	for _, k := range []string{"checked_control", "unchecked_control", "checked_hover_control", "unchecked_hover_control",
		"checked_locked_control", "unchecked_locked_control", "checked_locked_hover_control", "unchecked_locked_hover_control"} {
		if s, ok := c.Props[k].(string); ok && s != "" {
			look[s] = true
		}
	}
	want := "unchecked_control"
	if state {
		want = "checked_control"
	}
	show, _ := c.Props[want].(string)
	for _, k := range c.Children {
		if look[k.Name] && k.Name != show {
			continue
		}
		if kn := cv.node(k, game, clip); kn != nil {
			n.kids = append(n.kids, kn)
		}
	}
	return n
}

// elemToggle is the state of a toggle of a custom form's element (by the collection it is
// bound to) and what a click on it does.
func (cv *engineConv) elemToggle(c *jsonui.Control, n *uiInst) (bool, bool) {
	e := cv.b.elemAt(n.elem)
	if e == nil {
		return false, false
	}
	grid, _ := c.Var("$toggle_grid_collection_name").(string)
	if grid == "" {
		grid, _ = c.Props["toggle_grid_collection_name"].(string)
	}
	opt := itemOf(c)
	switch grid {
	case "custom_form":
		switch e.Type {
		case "toggle":
			n.act = "toggle"
			return e.On, true
		case "dropdown", "multiselect":
			n.act = "open"
			return cv.d.Open == n.elem+1, true
		}
	case "custom_dropdown":
		n.act, n.actVal = "pick", opt
		return e.Index == opt, true
	case "custom_multiselect":
		n.act, n.actVal = "multi", opt
		return opt >= 0 && opt < len(e.Selected) && e.Selected[opt], true
	}
	return false, false
}

// scroll draws a scrolling panel's content, scrolled by the bridge's offset and cut to its view;
// its scroll bar is left out (the bridge's arrows stand for it).
func (cv *engineConv) scroll(c *jsonui.Control, n *uiInst, game bool, clip *[4]float64) *uiInst {
	n.typ = "jk_scroll"
	find := func(prop string) *jsonui.Control {
		name, _ := c.Props[prop].(string)
		var hit *jsonui.Control
		if name == "" {
			return nil
		}
		c.Walk(func(x *jsonui.Control) {
			if hit == nil && x.Name == name {
				hit = x
			}
		})
		return hit
	}
	port, content := find("scroll_view_port"), find("scroll_content")
	bar := find("scroll_box_and_track_panel")
	if content == nil {
		return n
	}
	sc := cv.scale
	view := [4]float64{c.Rect[0] * sc, c.Rect[1] * sc, c.Rect[2] * sc, c.Rect[3] * sc}
	if port != nil {
		view = [4]float64{port.Rect[0] * sc, port.Rect[1] * sc, port.Rect[2] * sc, port.Rect[3] * sc}
	}
	step := 0
	if cv.d.Scroll != nil {
		step = cv.d.Scroll[n.key]
	}
	maxOff := math.Max(0, content.Rect[3]*sc-view[3])
	off := math.Min(float64(step), maxOff)
	n.scrollY = off
	cv.barParts = map[*jsonui.Control]bool{}
	for _, x := range []*jsonui.Control{bar, find("scrollbar_track"), find("scrollbar_box")} {
		if x != nil {
			cv.barParts[x] = true
		}
	}
	cv.content = content
	cv.contentInst = nil
	track, box := find("scrollbar_track"), find("scrollbar_box")
	for _, k := range c.Children {
		if bar != nil && k == bar {
			continue
		}
		holdsBar := false
		k.Walk(func(x *jsonui.Control) { holdsBar = holdsBar || (x == track && track != nil) || (x == box && box != nil) })
		if holdsBar && k != content {
			hasContent := false
			k.Walk(func(x *jsonui.Control) { hasContent = hasContent || x == content })
			if !hasContent {
				continue // the scroll bar: the bridge's arrows stand for it
			}
		}
		kn := cv.scrollKid(k, content, &view, off, game, clip)
		if kn != nil {
			n.kids = append(n.kids, kn)
		}
	}
	// The arrows go at the right edge of the whole panel, where its scroll bar is: over the view
	// they would sit on the rows' own click areas, which win.
	n.x, n.y, n.w, n.h = c.Rect[0]*sc, view[1], c.Rect[2]*sc, view[3]
	n.content = cv.contentInst
	return n
}

// scrollKid builds the part of a scrolling panel that holds its content: the content moved up by
// the offset and cut to the view.
func (cv *engineConv) scrollKid(k, content *jsonui.Control, view *[4]float64, off float64, game bool, clip *[4]float64) *uiInst {
	if cv.barParts[k] {
		return nil // the scroll bar: the bridge's arrows stand for it
	}
	if k == content {
		kn := cv.node(k, game, view)
		shiftInstY(kn, -off)
		cv.contentInst = kn
		kn.h = math.Max(kn.h, view[3])
		return kn
	}
	holds := false
	k.Walk(func(x *jsonui.Control) { holds = holds || x == content })
	if !holds {
		return cv.node(k, game, clip)
	}
	n := &uiInst{name: k.Name, key: k.Path(), d: map[string]any{}, ctl: k, typ: "panel", props: map[string]string{},
		visible: k.Visible, x: k.Rect[0] * cv.scale, y: k.Rect[1] * cv.scale, w: k.Rect[2] * cv.scale, h: k.Rect[3] * cv.scale,
		layer: int(k.Layer), game: game, elem: -1, clip: clip}
	for _, kk := range k.Children {
		if c := cv.scrollKid(kk, content, view, off, game, clip); c != nil {
			n.kids = append(n.kids, c)
		}
	}
	return n
}

func shiftInstY(k *uiInst, dy float64) {
	k.y += dy
	for _, c := range k.kids {
		shiftInstY(c, dy)
	}
}

// placeSlider puts a slider's box at its element's value: its middle at value * length, as the
// client does.
func (cv *engineConv) placeSlider(n *uiInst) {
	if cv.b.elemAt(n.elem) == nil {
		return
	}
	frac := cv.b.sliderFrac(n.elem)
	var walk func(k *uiInst)
	walk = func(k *uiInst) {
		if !k.visible {
			return
		}
		if k.typ == "slider_box" {
			shiftInst(k, n.x+frac*n.w-k.w/2-k.x)
			return
		}
		if k.name == "slider_progress" || k.name == "slider_progress_hover" {
			k.w *= frac
		}
		for _, c := range k.kids {
			walk(c)
		}
	}
	for _, k := range n.kids {
		walk(k)
	}
}

// modalTexts are the texts of the open option list (drawn over the rest).
func (cv *engineConv) modalTexts(out *DrawList) [2]int {
	r := cv.modal
	lo, hi := -1, -1
	for i, t := range out.Texts {
		in := float64(t.X) >= r[0]-1 && float64(t.Y) >= r[1]-1 && float64(t.X) <= r[0]+r[2]+1 && float64(t.Y) <= r[1]+r[3]+1
		if in {
			if lo < 0 {
				lo = i
			}
			hi = i + 1
		}
	}
	if lo < 0 {
		return [2]int{}
	}
	return [2]int{lo, hi}
}

// ownPictures reports whether a screen draws a picture of the packs' own, besides the form's
// button pictures: the game's dialog parts and item pictures alone make no screen of a pack's.
func ownPictures(lib *uiLib, d *DrawData, out *DrawList) bool {
	buttons := map[string]bool{}
	for _, b := range d.Buttons {
		buttons[strings.ToLower(trimPicExt(b.Image))] = true
	}
	for _, im := range out.Images {
		if im.W <= 0 || im.H <= 0 || buttons[im.Tex] {
			continue
		}
		if t := lib.textures[im.Tex]; t != nil && !t.game {
			return true
		}
	}
	return false
}

// findKid reports whether a control has a direct child of that name.
func findKid(c *jsonui.Control, name string) bool {
	for _, k := range c.Children {
		if k.Name == name {
			return true
		}
	}
	return false
}

// texts are the packs' English texts, the game's first (later packs win).
func (lib *uiLib) texts() map[string]string {
	lib.langOnce.Do(func() {
		var packs []jsonui.Pack
		if lib.gameSrc != nil {
			packs = append(packs, lib.gameSrc)
		}
		for _, p := range lib.packSrc {
			packs = append(packs, p)
		}
		lib.lang = jsonui.LoadLang(packs, "en_US")
	})
	return lib.lang
}
