package javapack

import (
	"encoding/json"
	"sync"

	"github.com/ezchr/delta/bedrockpack/jsonui"
	"math"
	"path"
	"sort"
	"strconv"
	"strings"
)

// Drawn form screens: a pack's own screen for server forms (ui/server_form.json and the files it
// uses) laid out the way the Bedrock client lays it out, as a list of pictures, texts and click
// areas (DrawList) that the bridge draws inside a Java dialog with the glyphs of uidraw_pack.go.
//
// This file reads the JSON UI controls and lays them out. It knows the parts screens for forms
// use: panels, stack panels, collection panels, grids, images (nine-sliced or not), labels and
// buttons; sizes in pixels, percent of the parent ("100% - 4px"), of the children ("100%c"),
// "fill" and "default"; anchors and offsets; layers; $variables and @inheritance across
// namespaces; bindings (global, collection and view, with the expressions of uiexpr.go) for
// texts, textures and visibility; factories whose #collection_length is bound; and the game's
// own controls screens use by name: common.scrolling_panel (its content is drawn, scrolled by
// the bridge), common.toggle (its checked or unchecked look; the bridge flips it on a click),
// and, with the game's pack as the base layer, its toggles, dropdowns, sliders and text boxes,
// which custom forms are made of (uidraw_custom.go).
//
// What is not here: animations, custom renderers other than item renderers, and the rest of the
// game's own controls. A screen that shows any other game control is not drawn: the form is a
// plain dialog then.

// uiLib is every control definition of the packs' ui files, by "namespace.name".
type uiLib struct {
	letters, ten int // the packs' own letters and the MinecraftTen letters (uidraw_face.go), 0: none
	places map[string]map[[3]int]bool // where the laid-out screens have each picture (place)
	defs map[string]map[string]any
	keys map[string]string // "namespace.name" -> its key in the file ("name@base"), for the base
	ns   map[string]string // "namespace.name" -> namespace
	// textures are the packs' pictures by path without extension (lower case), with their
	// nine-slice from the texture's .json.
	textures map[string]*uiTexture
	// root is the control a form of type "form" is shown with, croot the one a custom form is
	// (custom_form): "" when the packs do not change it.
	root, croot string
	// npc is the NPC dialogue screen (npc_interact.npc_screen) when a pack changes it: its
	// content and the controls the pack puts in it, as one control; nil otherwise.
	npc map[string]any
	// game names the controls of the game's own server_form.json (uiGameServerForm) that no
	// pack changed.
	game map[string]bool
	// vars are the packs' global variables (ui/_global_variables.json), under every screen's.
	vars map[string]any
	// side are the controls that show the scoreboard's sidebar (uidraw_side.go).
	side []any
	// gameSrc and packSrc are the packs read; jdefs their definitions for the JSON UI engine
	// (uidraw_engine.go), the bottom jgame packs being the game's.
	gameSrc *Source
	packSrc []*Source
	jdefs   *jsonui.Defs
	jgame   int
	// lang is the packs' English texts (texts/en_US.lang, the game's below), for the engine's
	// labels (gui.submit); made once.
	langOnce sync.Once
	lang     map[string]string
	jpacks   []jsonui.Pack
}

type uiTexture struct {
	data   []byte        // the picture's file, when it is not one of a pack's (a cut one)
	read   func() []byte // reads it from its pack
	once   sync.Once     // w, h
	w, h   int
	tga    bool
	rank   int    // picRank+1 of the file data came from (0: none yet); a lower rank replaces it
	pack   int    // index in the pack stack of the pack data came from
	nine   [4]int // left, top, right, bottom; all 0 when not nine-sliced
	isNine bool
	game   bool   // from the game's own pack: made only when a screen is seen to draw it
	base   [2]int // base_size, 0 when not given
}

// bytes is the picture's file.
func (t *uiTexture) bytes() []byte {
	if t.data == nil && t.read != nil {
		return t.read()
	}
	return t.data
}

func loadUILib(packs []*Source) *uiLib { return loadUILibOn(nil, packs) }

// loadUILibOn reads the packs over game, the game's own resource pack (its ui/ and textures/
// folders; nil when not given): the game's controls are what packs build on and change.
func loadUILibOn(game *Source, packs []*Source) *uiLib {
	lib := &uiLib{defs: map[string]map[string]any{}, keys: map[string]string{}, ns: map[string]string{},
		textures: map[string]*uiTexture{}, game: map[string]bool{}, vars: map[string]any{}, gameSrc: game, packSrc: packs}
	for name, def := range uiGameServerForm {
		full := "server_form." + name
		lib.defs[full], lib.keys[full], lib.ns[full], lib.game[full] = def, name, "server_form", true
	}
	// The variables the engine sets for every screen (generateGlobalVars): a PC with mouse
	// and keyboard.
	for k, v := range map[string]any{"$touch": false, "$gamepad": false, "$pocket_edition": false,
		"$desktop_screen": true, "$win10_edition": true, "$education_edition": false, "$is_holographic": false,
		"$is_ios": false, "$is_android": false, "$is_ps4": false, "$is_xboxone": false, "$is_nx": false,
		"$is_pregame": false, "$is_worldbuilder": false} {
		lib.vars[k] = v
	}
	all := packs
	if game != nil {
		all = append([]*Source{game}, packs...)
	}
	for si, s := range all { // later packs are on top: their definitions win
		isGame := s == game
		for _, n := range s.Files("ui/") {
			if strings.HasSuffix(n, "_global_variables.json") {
				b, _ := s.File(n)
				var gv map[string]any
				if json.Unmarshal(stripJSON(b), &gv) == nil {
					for k, v := range gv {
						lib.vars[k] = v
					}
				}
				continue
			}
			if !strings.HasSuffix(n, ".json") || strings.HasSuffix(n, "_ui_defs.json") {
				continue
			}
			b, _ := s.File(n)
			var file map[string]json.RawMessage
			if json.Unmarshal(stripJSON(b), &file) != nil {
				continue
			}
			var ns string
			if raw, ok := file["namespace"]; ok {
				_ = json.Unmarshal(raw, &ns)
			}
			if ns == "" {
				continue
			}
			slash := map[string]map[string]any{}
			for key, raw := range file {
				if key == "namespace" {
					continue
				}
				var m map[string]any
				if json.Unmarshal(raw, &m) != nil {
					continue
				}
				name := key
				if at := strings.IndexByte(key, '@'); at >= 0 {
					name = key[:at]
				}
				full := ns + "." + name
				if strings.Contains(name, "/") && (ns == "hud" || ns == "scoreboard") {
					slash[full] = m // a control inside another: applied once the file is read
					continue
				}
				if old, ok := lib.defs[full]; ok {
					// A pack that changes a control of another: its keys over the old ones and
					// its modifications applied, the old base kept when it names none.
					m = uiModify(old, m)
					if !strings.Contains(key, "@") {
						key = lib.keys[full]
					}
				} else if _, ok := m["modifications"]; ok {
					m = uiModify(nil, m) // a game control the packs do not have: its additions
				}
				lib.defs[full], lib.keys[full], lib.ns[full] = m, key, ns
				if isGame {
					lib.game[full] = true
				} else {
					delete(lib.game, full)
				}
			}
			lib.modifyInner(slash, isGame)
		}
		for _, n := range uiPictureFiles(s) {
			ext := path.Ext(n)
			key := strings.TrimSuffix(n, ext)
			t := lib.textures[key]
			if t == nil {
				t = &uiTexture{}
				lib.textures[key] = t
			}
			t.game = isGame
			switch ext {
			case ".png", ".tga", ".jpg", ".jpeg":
				// ResourcePackManager::loadTexture / ResourcePackLoader::load: the top pack that
				// has the path gives the picture, and inside that pack the first extension of the
				// image list (.tga, .png, .jpg, .jpeg) that exists.
				if r := picRank(ext) + 1; t.rank == 0 || si > t.pack || r < t.rank {
					t.read = func() []byte { f, _ := s.File(n); return f }
					t.tga, t.rank, t.pack = ext == ".tga", r, si
				}
			case ".json":
				var meta struct {
					Nine any    `json:"nineslice_size"`
					Base [2]int `json:"base_size"`
				}
				f, _ := s.File(n)
				if json.Unmarshal(stripJSON(f), &meta) == nil {
					t.base = meta.Base
					switch v := meta.Nine.(type) {
					case float64:
						n := int(v)
						t.nine, t.isNine = [4]int{n, n, n, n}, n > 0
					case []any:
						if len(v) == 4 {
							for i := range v {
								f, _ := v[i].(float64)
								t.nine[i] = int(f)
							}
							t.isNine = true
						} else if len(v) == 2 {
							a, _ := v[0].(float64)
							b, _ := v[1].(float64)
							t.nine, t.isNine = [4]int{int(a), int(b), int(a), int(b)}, true
						}
					}
				}
			}
		}
	}
	for k, t := range lib.textures {
		if t.rank == 0 {
			delete(lib.textures, k)
		}
	}
	// The form's screen, found as the client finds it: the screen for server forms is
	// server_form.third_party_server_screen, whose $screen_content (main_screen_content unless a
	// pack names another) is drawn. When that content is only the factory that makes the form's
	// control by its type (the game's own shape), the control the factory makes of a
	// "long_form" is the screen, drawn only when a pack has it; else the content is, the game's
	// form inside it left out where the pack draws over it.
	lib.npc = npcScreen(lib)
	lib.root, lib.croot = lib.formRoot("long_form"), lib.formRoot("custom_form")
	lib.side = lib.sideControls()
	lib.letters, lib.ten = facesOf(game, packs)
	return lib
}

// formContent is the form screen's content: main_screen_content unless a pack names another.
func (lib *uiLib) formContent() string {
	content := "server_form.main_screen_content"
	if tps, _ := lib.resolved("server_form.third_party_server_screen", 0); tps != nil {
		if sc, ok := tps["$screen_content"].(string); ok && sc != "" {
			content = lib.fullName("server_form", strings.TrimPrefix(sc, "@"))
		}
	}
	return content
}

// formRoot is the control the form screen shows for a form of this kind (long_form,
// custom_form), "" when it is the game's own.
func (lib *uiLib) formRoot(kind string) string {
	content := lib.formContent()
	root := ""
	if msc, _ := lib.resolved(content, 0); msc != nil {
		if ref, only := uiOnlyFactory(msc, kind); only {
			if ref != "" && !lib.isGame(lib.fullName("server_form", ref)) {
				root = ref
			}
		} else {
			root = content
		}
	}
	if root == "" {
		return ""
	}
	full := lib.fullName("server_form", root)
	if lib.defs[full] == nil {
		// A control the factory names some other way (a $variable, a binding): which one shows
		// is settled on the engine with the form's data; the content is the screen's root.
		if lib.defs[content] != nil && root != content {
			return content
		}
		return ""
	}
	return full
}

// npcScreen is the NPC dialogue screen as one panel (the screen's $screen_content and its own
// controls), when a server's pack defines or changes any control of npc_interact.
func npcScreen(lib *uiLib) map[string]any {
	changed := false
	for full := range lib.defs {
		if strings.HasPrefix(full, "npc_interact.") && !lib.game[full] {
			changed = true
			break
		}
	}
	if !changed {
		return nil
	}
	scr, _ := lib.resolved("npc_interact.npc_screen", 0)
	if scr == nil {
		return nil
	}
	var controls []any
	if sc, ok := scr["$screen_content"].(string); ok && sc != "" {
		controls = append(controls, map[string]any{"npc_content@" + lib.fullName("npc_interact", strings.TrimPrefix(sc, "@")): map[string]any{}})
	}
	if cs, ok := scr["controls"].([]any); ok {
		controls = append(controls, cs...)
	}
	out := map[string]any{"type": "panel", "controls": controls}
	for k, v := range scr {
		if strings.HasPrefix(k, "$") {
			out[k] = v
		}
	}
	return out
}

// uiOnlyFactory reports whether a control's children are only a factory with control_ids,
// and the control it makes for kind.
func uiOnlyFactory(d map[string]any, kind string) (string, bool) {
	controls, _ := d["controls"].([]any)
	if len(controls) != 1 {
		return "", false
	}
	cm, _ := controls[0].(map[string]any)
	if len(cm) != 1 {
		return "", false
	}
	for _, v := range cm {
		body, _ := v.(map[string]any)
		f := body
		if fm, ok := body["factory"].(map[string]any); ok {
			f = fm
		}
		ids, ok := f["control_ids"].(map[string]any)
		if !ok {
			return "", false
		}
		ref, _ := ids[kind].(string)
		return strings.TrimPrefix(ref, "@"), true
	}
	return "", false
}

// isGame reports whether full is a control of the game's own form screen that no pack has:
// its long_form or custom_form, or a part of uiGameServerForm no pack changed.
func (lib *uiLib) isGame(full string) bool {
	full = lib.norm(full)
	if lib.game[full] {
		return true
	}
	_, ok := lib.defs[full]
	return !ok && (full == "server_form.long_form" || full == "server_form.custom_form")
}

// isGameForm reports whether full is the game's own long_form or custom_form, which no pack
// changed: the form drawn the game's way, a plain dialog on Java.
func (lib *uiLib) isGameForm(full string) bool {
	full = lib.norm(full)
	return (full == "server_form.long_form" || full == "server_form.custom_form") && lib.isGame(full)
}

// norm gives a reference without a namespace the namespace of the first file that has it.
func (lib *uiLib) norm(ref string) string {
	ref = strings.TrimPrefix(ref, "@")
	if strings.Contains(ref, ".") || ref == "" {
		return ref
	}
	if _, ok := lib.defs["server_form."+ref]; ok {
		return "server_form." + ref
	}
	best := ""
	for k := range lib.defs {
		if strings.HasSuffix(k, "."+ref) && (best == "" || k < best) {
			best = k
		}
	}
	if best == "" {
		return ref
	}
	return best
}

// fullName is ref ("ns.name" or "name") as "ns.name", ns being the namespace it is used in.
func (lib *uiLib) fullName(ns, ref string) string {
	if strings.Contains(ref, ".") || ns == "" {
		return ref
	}
	return ns + "." + ref
}

// resolved is a control with every base it inherits from merged under it; "" in missing names
// the first base that is not in the packs (one of the game's own controls).
func (lib *uiLib) resolved(full string, depth int) (m map[string]any, missing string) {
	full = lib.norm(full)
	def := lib.defs[full]
	if def == nil {
		return nil, full
	}
	key := lib.keys[full]
	at := strings.IndexByte(key, '@')
	if at < 0 || depth > 24 {
		return def, ""
	}
	base := lib.fullName(lib.ns[full], key[at+1:])
	bm, miss := lib.resolved(base, depth+1)
	if bm == nil {
		return def, miss
	}
	return mergeDef(bm, def), miss
}

func mergeDef(base, over map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(over))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		out[k] = v
	}
	return out
}

// DrawData is what a form gives its screen.
type DrawData struct {
	Title, Body string
	Buttons     []FormButtonIn
	// Toggles are the states of the screen's toggles the player changed (by toggle key), Scroll
	// the scroll offsets of its scrolling panels (by panel key), both kept by the bridge.
	Toggles map[string]bool
	Scroll  map[string]int
	// Small lays a screen wider than SmallWidth out again with its fixed sizes scaled down.
	Small bool
	// ItemTexture gives the picture (a texture path) of the item an item renderer shows, from
	// its #item_id_aux (network id * 65536 + aux); nil or "": the renderer draws nothing.
	ItemTexture func(idAux int) string `json:"-"`
	// NPC lays out the packs' NPC dialogue screen (npc_interact) instead of the form screen:
	// Title is the NPC's name, Body the dialogue text, Buttons the NPC's buttons.
	NPC bool
	// Custom is a custom form's elements with their values now (uidraw_custom.go): the screen
	// is the packs' custom_form. Submit is its submit button's text, Open the dropdown or
	// multiselect whose option list is open (its element's index + 1; 0: none).
	Custom []FormElementIn
	Submit string
	Open   int
	// seenAll draws what scrolling panels hide too (finding the pictures a screen draws).
	seenAll bool
	// Side lays out the packs' sidebar (uidraw_side.go) with the scoreboard's title and lines;
	// showAll builds its hidden controls too (finding the pictures it may draw).
	Side    *SideData
	showAll bool
}

// engine reports whether the layout follows the engine in what long forms are still laid out
// without (nearest defaults, min_size and max_size, labels wrapped in their parent's width).
func (d *DrawData) engine() bool { return d.Custom != nil || d.Side != nil }

// DrawList is a screen laid out: what to draw, back to front, and where clicks go. Coordinates
// are GUI pixels from the top left of the screen's drawn part.
type DrawList struct {
	W, H   int
	X0, Y0 int // where the drawn part was on the canvas
	Images []DrawImage
	Texts  []DrawText
	Hits   []DrawHit
	// Ops is the draw order: an index into Images (>= 0) or into Texts (-1 - i).
	Ops []int
	// Missing names what could not be drawn (a game texture, a game control), for the log.
	Missing []string
}

type DrawImage struct {
	Tex        string // texture path, lower case, no extension
	X, Y, W, H int
	Tint       uint32     // the image's color (0xRRGGBB) the picture is multiplied by; 0: none
	at         [4]float64 // x, y, w, h as laid out, before they were put on whole pixels
}

// picture is a picture laid out at x, y, w, h, on whole pixels.
func picture(tex string, x, y, w, h float64, tint uint32) DrawImage {
	im := DrawImage{Tex: tex, Tint: tint, at: [4]float64{x, y, w, h}}
	im.X, im.Y, im.W, im.H = pixels(x, y, w, h)
	return im
}

// pixels puts a rectangle on whole pixels by its edges, not by its corner and size: no edge ends
// more than half a pixel from its place, and what touched still does.
func pixels(x, y, w, h float64) (int, int, int, int) {
	edge := func(at, size float64) (int, int) {
		from := round(at)
		n := round(at+size) - from
		if n == 0 && size >= 0.5 {
			n = 1
		}
		return from, n
	}
	px, pw := edge(x, w)
	py, ph := edge(y, h)
	return px, py, pw, ph
}

// hitAt is a click area over a rectangle, on the pixels its pictures are on.
func hitAt(x, y, w, h float64, button int) DrawHit {
	d := DrawHit{Button: button}
	d.X, d.Y, d.W, d.H = pixels(x, y, w, h)
	return d
}

// move shifts the picture by whole pixels.
func (im *DrawImage) move(dx, dy int) {
	im.X, im.Y = im.X+dx, im.Y+dy
	im.at[0], im.at[1] = im.at[0]+float64(dx), im.at[1]+float64(dy)
}

type DrawText struct {
	X, Y, W int
	Text    string // with § codes
	Color   [3]float64
	Shadow  bool
	Align   int  // 0 left, 1 center, 2 right
	Size    int  // text size: textNormal, textSmall (delta:us*) or textLarge (delta:ul*)
	HUD     bool // on the HUD, where §7 is another gray (hudGray)
}

// DrawHit is a click area: Button is the form's button number, or one of the Hit* actions.
type DrawHit struct {
	X, Y, W, H int
	Button     int
	Key        string // the toggle or scrolling panel it acts on; for HitElement what it does
	Arg        int    // scroll step (+/-) for HitScroll; 1 for a toggle of a radio group; the element for HitElement
	Val        int    // HitElement: the value it sets (a slider's step, an option)
}

const (
	HitClose  = -2
	HitToggle = -3
	HitScroll = -4
	// HitElement acts on a custom form's element Arg; Key says how (uidraw_custom.go).
	HitElement = -5
	// HitSubmit answers a custom form with its elements' values.
	HitSubmit = -6
)

// uiWeak is the key under which a control's variables keep the names of those holding defaults.
const uiWeak = "\x00weak"

// uiCanvas is the Bedrock screen size a form is laid out in: a 16:9 PC screen at a usual GUI
// scale. Only the part with something drawn is shown.
const uiCanvasW, uiCanvasH = 640, 360

type uiInst struct {
	name     string
	key      string // path of names, for state
	d        map[string]any
	vars     map[string]any // vs(): made from ctl's scope when first needed
	ctl      *jsonui.Control
	lines    []string // a label's lines as the engine wrapped them (§ codes kept); nil: wrap here
	least int // how many lines the game shows of a label whose lines are wrapped again
	lineStep float64  // and how far apart they are, in drawn pixels
	typ      string
	props    map[string]string
	coll     int
	kids     []*uiInst
	visible  bool
	x, y     float64
	w, h     float64
	layer    int
	clip     *[4]float64
	scrollY  float64
	scrollOf *uiInst // the scrolling panel this content scrolls in
	content  *uiInst // a scrolling panel's content, when it is not one of its children
	bg       *uiInst // a scrolling panel's background
	toggle   string  // for a game toggle: its state key
	radio    bool    // the toggle is one of a radio group
	order    int
	game     bool // defined by the game's own pack, not a server's
	// elem is the custom form element a control acts on (-1: none), act how (HitElement's Key),
	// actVal the value it sets; modal marks an open dropdown's option list.
	elem   int
	act    string
	actVal int
	modal  bool
}

type uiBuild struct {
	lib     *uiLib
	data    *DrawData
	missing []string
	n       int
	globals map[string]string
	toggles map[string]*uiInst // toggle name -> instance (for source_control_name)
	named   map[string]*uiInst // any control by its name, once bound (for source_control_name)
	scale   float64
	// gameForm: the game's own form control shows in the screen; it is left out, so the
	// screen is drawn only when the pack's own parts cover it.
	gameForm bool
	// gameContent: the game's own form content (a control of its server_form.json) shows.
	gameContent bool
	// inEdit counts the text boxes being built: their place holders are left out.
	inEdit int
	// aux is the #item_id_aux of the nearest control above that has one (an item slot).
	aux string
	// origin is whether the control inst builds comes from the game's own pack.
	origin bool
	// elem is the custom form element whose control is being built (-1: none).
	elem int
	// modal is where an open dropdown's option list is, once laid out; modalTexts its texts
	// (from, to).
	modal      *[4]float64
	modalTexts [2]int
}

// from builds a control of the definition ref names (game: of the game's own pack).
func (b *uiBuild) from(ref string, game bool, f func() *uiInst) *uiInst {
	old := b.origin
	b.origin = game
	c := f()
	b.origin = old
	if game && c != nil && c.visible && strings.HasPrefix(b.lib.norm(strings.TrimPrefix(ref, "@")), "server_form.") {
		b.gameContent = true
	}
	return c
}

// gameDef reports whether a control reference names a definition of the game's own pack.
func (b *uiBuild) gameDef(ref string) bool {
	return b.lib.game[b.lib.norm(strings.TrimPrefix(ref, "@"))]
}

// LayoutForm lays out the screen the packs show for an action form with this data. ok is false
// when the screen is the game's own (a plain form) or a part of it cannot be drawn.
func (lib *uiLib) LayoutForm(d *DrawData) (dl *DrawList, ok bool) {
	dl, ok = lib.layoutAt(d, 1)
	if ok && !d.Small {
		// Original size: as big on the screen as the Bedrock client draws it. Bedrock lays a
		// screen out 640 units across a usual window; Java's automatic GUI scale gives that
		// window OriginalWidth pixels, so the screen takes the biggest step that keeps it inside
		// them (a wider dialog is cut at the window's edges).
		for _, sc := range originalScales {
			if fitsOriginal(dl, sc) || sc == originalScales[len(originalScales)-1] {
				if sc == 1 {
					return dl, ok
				}
				if bdl, bok := lib.layoutAt(d, sc); bok && (fitsOriginal(bdl, 1) || sc == originalScales[len(originalScales)-1]) {
					return bdl, true
				}
			}
		}
		return dl, ok
	}
	if !ok || !d.Small || dl.W <= SmallWidth && dl.H <= SmallHeight {
		return dl, ok
	}
	if sdl, sok := lib.layoutAt(d, smallScaleFor(dl)); sok {
		return sdl, true
	}
	return dl, ok
}

// SmallWidth and SmallHeight are the room the small layout fits a screen in, GUI pixels: a
// 768-pixel-high window at GUI scale 3 has about 150 under the dialog's title and above its
// button. Below smallMinScale the small font's lines run into each other, so a screen that
// would need less stays at that scale and scrolls.
const (
	SmallWidth    = 400
	SmallHeight   = 150
	smallMinScale = 0.7
)

// OriginalWidth and OriginalHeight are what the original size fits, in GUI pixels: the dialog's
// room in a 1920 x 1080 Java window at GUI scale 3 (640 x 360, less the title above and the
// button below, about 105). Smaller windows or bigger GUI scales use the small size.
const (
	OriginalWidth  = 630
	OriginalHeight = 255
)

// fitsOriginal reports whether a screen laid out at scale 1 fits the original size at sc.
func fitsOriginal(dl *DrawList, sc float64) bool {
	return float64(dl.W)*sc <= OriginalWidth && float64(dl.H)*sc <= OriginalHeight
}

// originalScales are the steps the original size takes, biggest first.
var originalScales = []float64{1.5, 1.25, 1, 0.9, 0.8, 0.7, 0.6, 0.5}

// MaxDrawWidth is the widest a drawn screen can be: a dialog's text is at most 1024 wide.
const MaxDrawWidth = 1012

// bigScales are the steps the original size scales up by, biggest first; the pack has the
// pictures at each.
var bigScales = []float64{1.5, 1.25}

// smallScales are the steps the small layout scales by; the pack has the pictures at each.
var smallScales = []float64{0.5, 0.6, 0.7, 0.8, 0.9}

// SmallScale is the biggest step that brings a screen w wide to SmallWidth or under.
// smallScaleFor is the biggest step that brings a screen laid out at scale 1 inside SmallWidth x
// SmallHeight.
func smallScaleFor(dl *DrawList) float64 {
	low := smallScales[0]
	for i := len(smallScales) - 1; i >= 0; i-- {
		sc := smallScales[i]
		if sc < smallMinScale {
			continue
		}
		low = sc
		if float64(dl.W)*sc <= SmallWidth && float64(dl.H)*sc <= SmallHeight {
			return sc
		}
	}
	// Too big for the room at the smallest readable scale: the widest that fits across, if any.
	if w := SmallScale(dl.W); w < low {
		return w
	}
	return low
}

func SmallScale(w int) float64 {
	for i := len(smallScales) - 1; i >= 0; i-- {
		if float64(w)*smallScales[i] <= SmallWidth {
			return smallScales[i]
		}
	}
	return smallScales[0]
}

// small is the text size the layout uses: small when scaled down, large when scaled up.
func (b *uiBuild) small() int {
	switch {
	case b.scale < 1:
		return textSmall
	case b.scale > 1:
		return textLarge
	}
	return textNormal
}

func (lib *uiLib) layoutAt(d *DrawData, scale float64) (dl *DrawList, ok bool) {
	if lib == nil {
		return nil, false
	}
	if d.Side == nil && !d.showAll {
		return lib.engineLayout(d, scale)
	}
	rootName := lib.root
	if d.Custom != nil {
		rootName = lib.croot
	}
	if (rootName == "" && !d.NPC) || (d.NPC && lib.npc == nil) {
		return nil, false
	}
	b := &uiBuild{lib: lib, data: d, toggles: map[string]*uiInst{}, scale: scale, elem: -1,
		globals: map[string]string{"#title_text": d.Title, "#form_text": d.Body, "#gamepad_helper_visible": "false",
			"#default_visibility": "true"}}
	if d.Custom != nil {
		b.customGlobals()
	}
	var def map[string]any
	if d.NPC {
		// The player's (student's) view of the dialogue: its text, the NPC's name, its buttons.
		def = lib.npc
		for k, v := range map[string]string{"#dialogtext": d.Body, "#npc_name": d.Title,
			"#student_view_visible": "true", "#teacher_view_visible": "false", "#student_button_visible": "true",
			"#basic_visible": "false", "#advanced_visible": "false"} {
			b.globals[k] = v
		}
	} else {
		var miss string
		def, miss = lib.resolved(rootName, 0)
		if miss != "" {
			return nil, false
		}
		b.origin = lib.game[rootName]
	}
	if d.Custom != nil && lib.isFormControl(rootName) {
		// The form's control itself (the factory's custom_form): inside the screen, at its own
		// size and place.
		def = map[string]any{"type": "panel", "controls": []any{map[string]any{"form@" + rootName: map[string]any{}}}}
	}
	root := b.inst("root", "root", def, lib.vars, -1, 0)
	if root == nil || len(b.missing) > 0 {
		dl := &DrawList{Missing: b.missing}
		return dl, false
	}
	root.x, root.y, root.w, root.h = 0, 0, uiCanvasW, uiCanvasH
	b.layoutKids(root)
	out := &DrawList{}
	b.emit(root, out, 0, nil)
	if len(out.Images) == 0 {
		return out, false
	}
	uiDropBackdrops(out)
	b.modalHits(out)
	if b.gameContent && d.Custom == nil {
		// The game's own form content shows (a pack that only dresses the game's dialog):
		// the game's form, a plain dialog.
		out.Missing = append(out.Missing, "game control server_form content")
		return out, false
	}
	if b.gameForm && !uiCovers(out) {
		// The game's form shows and the pack only adds to it: a plain dialog.
		out.Missing = append(out.Missing, "game control server_form.long_form")
		return out, false
	}
	out.finish()
	return out, true
}

// uiDropBackdrops leaves out the pictures that cover the whole screen (a dimmed or tinted
// backdrop, often a fixed 1920x1080): on Java the dialog is over the game already, and the
// screen's drawn part is what is inside them.
func uiDropBackdrops(dl *DrawList) {
	drop := map[int]bool{}
	for i, im := range dl.Images {
		if im.X <= 0 && im.Y <= 0 && im.X+im.W >= uiCanvasW && im.Y+im.H >= uiCanvasH {
			drop[i] = true
		}
	}
	if len(drop) == 0 || len(drop) == len(dl.Images) {
		return
	}
	ops := dl.Ops[:0]
	for _, op := range dl.Ops {
		if op < 0 || !drop[op] {
			ops = append(ops, op)
		}
	}
	dl.Ops = ops
	for i := range dl.Images {
		if drop[i] {
			dl.Images[i].W, dl.Images[i].H = 0, 0 // kept for the indexes, drawn as nothing
		}
	}
}

// uiButtonCollection reports whether a collection is the screen's buttons: a form's, or an NPC
// dialogue's (its student view).
func uiButtonCollection(name string) bool {
	return name == "form_buttons" || name == "student_buttons_collection"
}

// uiCovers reports whether a screen's own pictures are a screen of their own: at least a
// quarter of the canvas, where the game's form behind them is not missed.
func uiCovers(dl *DrawList) bool {
	x0, y0, x1, y1 := math.MaxInt, math.MaxInt, math.MinInt, math.MinInt
	for _, im := range dl.Images {
		x0, y0 = min(x0, im.X), min(y0, im.Y)
		x1, y1 = max(x1, im.X+im.W), max(y1, im.Y+im.H)
	}
	return x1 > x0 && (x1-x0)*(y1-y0) >= uiCanvasW*uiCanvasH/4
}

// inst builds the control and, when it shows, its children.
func (b *uiBuild) inst(name, key string, d map[string]any, parentVars map[string]any, coll int, depth int) *uiInst {
	if depth > 48 || b.n > 20000 {
		return nil
	}
	b.n++
	vars := make(map[string]any, len(parentVars)+4)
	for k, v := range parentVars {
		vars[k] = v
	}
	// A value that names a variable ("$slider_box_layout": "$slider_box_layout") is that
	// variable of the enclosing scope.
	outer := func(v any) any {
		if s, ok := v.(string); ok && strings.HasPrefix(s, "$") {
			if pv, ok := parentVars[s]; ok {
				return pv
			}
		}
		return v
	}
	// A default gives way to a value set on the way down, not to an enclosing default: the
	// nearest default holds (weak names the variables that hold a default).
	weak := map[string]bool{}
	if pw, ok := parentVars[uiWeak].(map[string]bool); ok {
		for k := range pw {
			weak[k] = true
		}
	}
	for k, v := range d {
		if strings.HasPrefix(k, "$") && strings.HasSuffix(k, "|default") {
			k = strings.TrimSuffix(k, "|default")
			if _, ok := vars[k]; !ok || (weak[k] && b.data.engine()) {
				vars[k] = outer(v)
				weak[k] = true
			}
		}
	}
	for k, v := range d {
		if strings.HasPrefix(k, "$") && !strings.Contains(k, "|") {
			vars[k] = outer(v)
			delete(weak, k)
		}
	}
	vars[uiWeak] = weak
	// variables: blocks of $variables set when their requires holds. A string requires is
	// always true (ENGINE_NOTES 12.6), a bool or a bool variable is itself.
	if list, ok := d["variables"].([]any); ok {
		for _, raw := range list {
			m, _ := raw.(map[string]any)
			apply := false
			switch r := m["requires"].(type) {
			case bool:
				apply = r
			case string:
				apply = r != ""
				if v, ok := vars[r].(bool); ok && strings.HasPrefix(r, "$") {
					apply = v
				}
			}
			if !apply {
				continue
			}
			for k, v := range m {
				if strings.HasPrefix(k, "$") {
					vars[k] = v
				}
			}
		}
	}
	n := &uiInst{name: name, key: key, d: d, vars: vars, coll: coll, props: map[string]string{}, visible: true, game: b.origin, elem: -1}

	if ci, ok := b.val(n, "collection_index").(float64); ok {
		n.coll = int(ci)
	}
	n.typ, _ = b.val(n, "type").(string)
	switch ig := n.d["ignored"].(type) {
	case bool:
		if ig {
			return nil
		}
	case string:
		// Settled from the $variables of the enclosing scope; an expression that cannot be
		// decided keeps the control (ENGINE_NOTES 2).
		if v, ok := subst(ig, parentVars, 0).(bool); ok {
			if v {
				return nil
			}
		} else if s, ok := subst(ig, parentVars, 0).(string); ok {
			vs := map[string]string{}
			for k, v := range parentVars {
				switch t := v.(type) {
				case string:
					vs[k] = t
				case bool:
					vs[k] = strconv.FormatBool(t)
				case float64:
					vs[k] = strconv.FormatFloat(t, 'f', -1, 64)
				}
			}
			if r, err := evalUI(s, vs); err == nil && r.truth() {
				return nil
			}
		}
	}
	if v, ok := b.val(n, "visible").(bool); ok {
		n.visible = v
	}
	b.bind(n)
	if b.named == nil {
		b.named = map[string]*uiInst{}
	}
	b.named[name] = n
	if v, ok := n.props["#visible"]; ok {
		n.visible = v == "true" || (v != "false" && v != "" && v != "0")
	}
	if b.data.showAll {
		n.visible = true
	}
	if !n.visible {
		return n
	}
	if l, ok := b.val(n, "layer").(float64); ok {
		n.layer = int(l)
	}
	if v, ok := n.props["#item_id_aux"]; ok {
		old := b.aux
		b.aux = v
		defer func() { b.aux = old }()
	}
	if n.typ == "label" || n.typ == "image" {
		b.kids(n, depth, nil) // a picture or text may hold controls of its own
		return n
	}
	// The game's toggle and scrolling panel, which screens use by name.
	if n.typ == "scroll_view" {
		// The inside of the game's scrolling panel: its content, scrolled by the bridge.
		if _, ok := vars["$scrolling_content"]; ok {
			n.typ = "jk_scroll"
		} else {
			return n
		}
	}
	if n.typ == "" {
		if _, ok := vars["$scrolling_content"]; ok {
			n.typ = "jk_scroll"
		} else if _, ok := vars["$toggle_name"]; ok {
			n.typ = "jk_toggle"
		}
	}
	if (n.typ == "toggle" || n.typ == "dropdown") && vars["$toggle_name"] != nil {
		n.typ = "jk_toggle" // the game's toggle (common.toggle) and dropdown button, from its own pack
	}
	switch n.typ {
	case "jk_scroll":
		ref, _ := vars["$scrolling_content"].(string)
		full := b.lib.fullName("", ref)
		cd, miss := b.lib.resolved(full, 0)
		if cd == nil || miss != "" {
			b.miss("scroll content " + ref)
			return n
		}
		if c := b.from(full, b.gameDef(full), func() *uiInst { return b.inst("content", key+"/content", cd, vars, n.coll, depth+1) }); c != nil {
			c.scrollOf = n
			n.kids = append(n.kids, c)
		}
		if show, _ := vars["$show_background"].(bool); show && b.data.Custom != nil {
			// The panel's background control (a dropdown's list has one), the panel's size.
			ref, _ := vars["$scroll_background_image_control"].(string)
			if bd, miss := b.lib.resolved(b.lib.fullName("", strings.TrimPrefix(ref, "@")), 0); bd != nil && miss == "" {
				bd = mergeDef(bd, map[string]any{"size": []any{"100%", "100%"}})
				n.bg = b.from(ref, b.gameDef(ref), func() *uiInst { return b.inst("background", key+"/background", bd, vars, n.coll, depth+1) })
			}
		}
		return n
	case "jk_toggle":
		tname, _ := vars["$toggle_name"].(string)
		idx := 0
		if f, ok := vars["$toggle_group_forced_index"].(float64); ok {
			idx = int(f)
		}
		state := false
		if f, ok := vars["$toggle_default_state"].(bool); ok {
			state = f
		}
		radio, _ := vars["$radio_toggle_group"].(bool)
		if radio {
			if f, ok := vars["$toggle_group_default_selected"].(float64); ok {
				state = int(f) == idx
			}
		}
		n.toggle, n.radio = tname+"#"+strconv.Itoa(idx), radio
		if v, ok := b.data.Toggles[n.toggle]; ok {
			state = v
		}
		if on, ok := b.elemToggle(n); ok {
			state = on // a custom form's toggle, dropdown or option: its element's value
		}
		n.props["#toggle_state"] = strconv.FormatBool(state)
		b.toggles[tname+"#"+strconv.Itoa(idx)] = n
		b.toggles[name] = n
		look := "$unchecked_control"
		if state {
			look = "$checked_control"
		}
		ref, _ := vars[look].(string)
		cd, miss := b.lib.resolved(b.lib.fullName("", ref), 0)
		if cd == nil || miss != "" {
			b.miss("toggle look " + ref)
			return n
		}
		if c := b.from(ref, b.gameDef(ref), func() *uiInst { return b.inst("look", key+"/look", cd, vars, n.coll, depth+1) }); c != nil {
			n.kids = append(n.kids, c)
		}
		return n
	case "custom":
		// A renderer of the game's: an item renderer draws its item's picture, the others
		// (hover text, ...) nothing, their place kept.
		if r, _ := b.val(n, "renderer").(string); strings.Contains(r, "item_renderer") {
			n.typ = "jk_item"
			if v, ok := n.props["#item_id_aux"]; ok {
				n.props["#jk_item"] = v
			} else {
				n.props["#jk_item"] = b.aux
			}
		}
		return n
	case "slider":
		// The game's slider: its bar and its box, placed by the element's value (layoutKids);
		// a click area for each step (emit).
		n.typ, n.elem = "jk_slider", b.elem
	case "panel", "stack_panel", "collection_panel", "grid", "button", "input_panel", "screen", "factory", "edit_box", "slider_box", "tooltip_trigger", "":
	default:
		b.miss("control type " + n.typ)
		return n
	}
	if n.typ == "input_panel" && b.data.Open > 0 && b.elem == b.data.Open-1 {
		if m, _ := b.val(n, "modal").(bool); m {
			n.modal = true // the open dropdown's option list
		}
	}
	if n.typ == "edit_box" {
		// A text box shows its text (an NPC dialogue's, read only); its place holder is for
		// an empty box. A custom form's text box shows its place holder while it is empty.
		hide := 1
		if e := b.element(); e != nil && e.Type == "input" {
			n.elem = b.elem
			if e.Input == "" {
				hide = 0
			}
		}
		b.inEdit += hide
		b.kids(n, depth, nil)
		b.inEdit -= hide
		return n
	}
	if n.typ == "button" || n.typ == "slider_box" || n.typ == "jk_slider" || n.typ == "tooltip_trigger" {
		// A button shows its default look; hover and pressed looks are left out.
		def, _ := b.val(n, "default_control").(string)
		skip := map[string]bool{}
		for _, k := range []string{"hover_control", "pressed_control", "locked_control", "indent_control"} {
			if s, ok := b.val(n, k).(string); ok && s != "" && s != def {
				skip[s] = true
			}
		}
		b.kids(n, depth, skip)
		return n
	}
	// A factory makes its control #collection_length times (or once per form button).
	f, ok := b.val(n, "factory").(map[string]any)
	if !ok && n.typ == "factory" {
		f, ok = subst(n.d, n.vs(), 0).(map[string]any), true // a control of type factory
	}
	if ok {
		ref, _ := f["control_name"].(string)
		if ref == "" {
			if ids, ok := f["control_ids"].(map[string]any); ok {
				// The control for the kind of thing made: a form's button (its elements are
				// buttons here), else the form's control by its type.
				kind := "long_form"
				if b.data.Custom != nil {
					kind = "custom_form"
				}
				cn, _ := b.val(n, "collection_name").(string)
				if uiButtonCollection(cn) {
					kind = "button"
				}
				if cn == "custom_form" {
					b.customFactory(n, ids, key, depth)
					b.kids(n, depth, nil)
					return n
				}
				ref, _ = ids[kind].(string)
			}
		}
		ref = strings.TrimPrefix(ref, "@")
		if b.factoryByIDs(n, f, key, depth) {
			b.kids(n, depth, nil)
			return n
		}
		count := -1
		if s, ok := n.props["#collection_length"]; ok {
			count, _ = strconv.Atoi(strings.TrimSpace(s))
		} else if cn, _ := b.val(n, "collection_name").(string); uiButtonCollection(cn) {
			count = len(b.data.Buttons)
		} else if f["control_name"] == nil && ref != "" {
			// The factory of the form's control by its type: it makes the one control.
			if b.skipGameForm(b.lib.fullName("server_form", ref)) {
				b.gameForm = true
				ref = ""
			}
			count = 1
		}
		if ref != "" && count > 0 {
			cd, miss := b.lib.resolved(b.lib.fullName("", ref), 0)
			if cd == nil || miss != "" {
				b.miss("control " + ref)
				return n
			}
			for i := 0; i < count && i < 200; i++ {
				ci := n.coll
				if cn, _ := b.val(n, "collection_name").(string); cn != "" {
					ci = i
				}
				if c := b.from(ref, b.gameDef(ref), func() *uiInst { return b.inst(ref, key+"/"+strconv.Itoa(i), cd, n.vs(), ci, depth+1) }); c != nil {
					n.kids = append(n.kids, c)
				}
			}
		}
	}
	if n.typ == "grid" {
		if ref, ok := b.val(n, "grid_item_template").(string); ok {
			cd, miss := b.lib.resolved(b.lib.fullName("", strings.TrimPrefix(ref, "@")), 0)
			if cd == nil || miss != "" {
				b.miss("control " + ref)
				return n
			}
			count := len(b.data.Buttons)
			if gd, ok := b.val(n, "grid_dimensions").([]any); ok && len(gd) == 2 {
				c, _ := gd[0].(float64)
				r, _ := gd[1].(float64)
				count = int(c * r)
			}
			if m, ok := b.val(n, "maximum_grid_items").(float64); ok && int(m) < count {
				count = int(m)
			}
			for i := 0; i < count && i < 200; i++ {
				if c := b.from(ref, b.gameDef(ref), func() *uiInst { return b.inst("item", key+"/"+strconv.Itoa(i), cd, n.vs(), i, depth+1) }); c != nil {
					n.kids = append(n.kids, c)
				}
			}
		}
	}
	b.kids(n, depth, nil)
	return n
}

// factoryByIDs builds a factory's children by name: its #collection_length names an entry of its
// property_bag that is a list of control ids ("#jk_r8": ["s2_menu"]), and each is made from
// control_ids (ENGINE_NOTES 12: an array of strings makes one child per entry, by that id).
func (b *uiBuild) factoryByIDs(n *uiInst, f map[string]any, key string, depth int) bool {
	ids, _ := f["control_ids"].(map[string]any)
	v := strings.TrimSpace(n.props["#collection_length"])
	if len(ids) == 0 || !strings.HasPrefix(v, "#") {
		return false
	}
	bag, _ := b.val(n, "property_bag").(map[string]any)
	list, ok := bag[v].([]any)
	if !ok {
		return false
	}
	for i, e := range list {
		id, _ := e.(string)
		ref, _ := ids[id].(string)
		ref = strings.TrimPrefix(ref, "@")
		if ref == "" {
			continue
		}
		cd, miss := b.lib.resolved(b.lib.fullName("", ref), 0)
		if cd == nil || miss != "" {
			b.miss("control " + ref)
			return true
		}
		if c := b.from(ref, b.gameDef(ref), func() *uiInst { return b.inst(id, key+"/"+strconv.Itoa(i), cd, n.vs(), n.coll, depth+1) }); c != nil {
			n.kids = append(n.kids, c)
		}
	}
	return true
}

func (b *uiBuild) kids(n *uiInst, depth int, skip map[string]bool) {
	controls, _ := b.val(n, "controls").([]any) // "controls": "$dropdown_content_controls" too
	for _, c := range controls {
		cm, _ := c.(map[string]any)
		keys := make([]string, 0, len(cm))
		for k := range cm {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, key := range keys {
			body, _ := cm[key].(map[string]any)
			if body == nil {
				continue
			}
			name := key
			def := body
			game, gref := n.game, "" // an inline control: where its parent is defined
			if at := strings.IndexByte(key, '@'); at >= 0 {
				name = key[:at]
				if strings.HasPrefix(name, "$") {
					// A name from a variable ("$control_name@..."): its value.
					if s, ok := n.vs()[name].(string); ok && s != "" {
						name = s
					}
				}
				ref := key[at+1:]
				if strings.HasPrefix(ref, "$") {
					// A base named by a variable ("name@$var"): the variable's value here.
					for i := 0; i < 8 && strings.HasPrefix(ref, "$"); i++ {
						v, ok := body[ref]
						if !ok {
							v = n.vs()[ref]
						}
						s, _ := v.(string)
						ref = strings.TrimPrefix(s, "@")
					}
					if ref == "" {
						continue
					}
				}
				if b.skipGameForm(ref) {
					// The game's form: left out, the screen drawn only when the pack covers it.
					if b.shows(n, body) {
						b.gameForm = true
					}
					continue
				}
				var base map[string]any
				if ref != "common.scrolling_panel" && ref != "common.toggle" {
					base, _ = b.lib.resolved(ref, 0) // the game's own two are drawn by name
				}
				if base == nil {
					// The game's own control: only its toggle and scrolling panel are known.
					switch ref {
					case "common.scrolling_panel":
						def = mergeDef(map[string]any{"type": "jk_scroll"}, body)
					case "common.toggle":
						def = mergeDef(map[string]any{"type": "jk_toggle"}, body)
					default:
						def = nil
						if !b.shows(n, body) {
						} else if b.lib.isGame(ref) {
							b.gameForm = true // the game's form: left out (layoutAt)
						} else {
							b.miss("game control " + ref)
						}
					}
				} else {
					def = mergeDef(base, body)
					game, gref = b.gameDef(ref), ref
				}
			}
			if def == nil || skip[name] || (b.inEdit > 0 && name == "place_holder") {
				continue
			}
			if c := b.from(gref, game, func() *uiInst { return b.inst(name, n.key+"/"+name, def, n.vs(), n.coll, depth+1) }); c != nil {
				n.kids = append(n.kids, c)
			}
		}
	}
}

// shows reports whether a control of the game's own would show: it has no binding that hides
// it here. The game's long_form in a router is hidden for a screen's title.
func (b *uiBuild) shows(parent *uiInst, body map[string]any) bool {
	probe := &uiInst{d: body, vars: parent.vs(), coll: parent.coll, props: map[string]string{}}
	if v, ok := b.val(probe, "visible").(bool); ok && !v {
		return false
	}
	b.bind(probe)
	if v, ok := probe.props["#visible"]; ok {
		return v == "true"
	}
	return true
}

func (b *uiBuild) miss(what string) {
	for _, m := range b.missing {
		if m == what {
			return
		}
	}
	if len(b.missing) < 20 {
		b.missing = append(b.missing, what)
	}
}

// val is a key of the control with $variables put in.
func (b *uiBuild) val(n *uiInst, key string) any {
	v, ok := n.d[key]
	if !ok {
		return nil
	}
	return subst(v, n.vs(), 0)
}

func subst(v any, vars map[string]any, depth int) any {
	switch t := v.(type) {
	case string:
		if strings.HasPrefix(t, "$") && depth < 8 {
			if r, ok := vars[t]; ok {
				return subst(r, vars, depth+1)
			}
		}
		return t
	case []any:
		out := make([]any, len(t))
		for i := range t {
			out[i] = subst(t[i], vars, depth)
		}
		return out
	}
	return v
}

// bind runs the control's bindings into its properties.
func (b *uiBuild) bind(n *uiInst) {
	list, _ := b.val(n, "bindings").([]any)
	if b.data.Side != nil {
		list = viewsLast(list)
	}
	for _, raw := range list {
		m, _ := raw.(map[string]any)
		if m == nil {
			continue
		}
		get := func(k string) string {
			s, _ := subst(m[k], n.vs(), 0).(string)
			return s
		}
		typ := get("binding_type")
		name, override := get("binding_name"), get("binding_name_override")
		name = exprVars(name, n.vs())
		if override == "" {
			override = name
		}
		switch typ {
		case "", "global", "none":
			if v, ok := b.globals[name]; ok {
				n.props[override] = v
			} else if b.data.engine() && strings.HasPrefix(strings.TrimSpace(name), "(") {
				if v, err := evalUI(name, b.globals); err == nil {
					n.props[override] = v.str()
				}
			}
		case "collection":
			if vals := b.customCollection(get("binding_collection_name"), n); vals != nil {
				if v, ok := vals[name]; ok {
					n.props[override] = v
				} else if strings.HasPrefix(strings.TrimSpace(name), "(") {
					for k, v := range b.globals {
						if _, ok := vals[k]; !ok {
							vals[k] = v
						}
					}
					if v, err := evalUI(name, vals); err == nil {
						n.props[override] = v.str()
					}
				}
				continue
			}
			if !uiButtonCollection(get("binding_collection_name")) || n.coll < 0 || n.coll >= len(b.data.Buttons) {
				if name == "#form_button_text" || name == "#form_button_texture" || name == "#student_button_text" {
					n.props[override] = ""
				}
				continue
			}
			btn := b.data.Buttons[n.coll]
			switch name {
			case "#form_button_text", "#student_button_text":
				n.props[override] = btn.Text
			case "#form_button_texture":
				n.props[override] = btn.Image
			case "#form_button_texture_file_system":
				n.props[override] = "InUserPackage"
			default:
				// An NPC button's details (a command button: not a link), or an expression of
				// them ("(not #is_url_button)").
				vals := map[string]string{"#is_url_button": "false", "#is_url_action": "false",
					"#student_button_text": btn.Text, "#form_button_text": btn.Text}
				if v, ok := vals[name]; ok {
					n.props[override] = v
				} else if strings.HasPrefix(strings.TrimSpace(name), "(") {
					if v, err := evalUI(name, vals); err == nil {
						n.props[override] = v.str()
					}
				}
			}
		case "view":
			src, target := get("source_property_name"), get("target_property_name")
			if target == "" {
				continue
			}
			if ctl := get("source_control_name"); ctl != "" {
				// "($dropdown_name)": the name a variable holds
				ctl = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(ctl), "("), ")")
				if strings.HasPrefix(ctl, "$") {
					ctl, _ = n.vs()[ctl].(string)
				}
				if t := b.toggles[ctl]; t != nil {
					if v, ok := t.props[src]; ok {
						n.props[target] = v
						continue
					}
				}
				if t := b.named[ctl]; t != nil {
					if v, ok := t.props[src]; ok {
						n.props[target] = v
						continue
					}
				}
				if src == "#toggle_state" {
					n.props[target] = "false"
				}
				continue
			}
			vars := make(map[string]string, len(n.props)+len(b.globals))
			for k, v := range b.globals {
				vars[k] = v
			}
			for k, v := range n.props {
				vars[k] = v
			}
			numeric := false
			if s := strings.TrimSpace(src); strings.HasSuffix(s, "+ 0)") {
				src, numeric = s[1:len(s)-4], true
			}
			v, err := evalUI(src, vars)
			if err == errUnknown && target == "#collection_length" {
				v, err = evalUILax(src, vars) // a fold that starts from a property never set
			}
			if err != nil {
				continue
			}
			s := v.str()
			if numeric {
				s = strings.TrimSpace(s)
				if _, err := strconv.Atoi(s); err != nil {
					s = "0"
				}
			}
			n.props[target] = s
		}
	}
}

// ---- layout ----

func (b *uiBuild) shown(kids []*uiInst) []*uiInst {
	out := kids[:0:0]
	for _, k := range kids {
		if k.visible {
			out = append(out, k)
		}
	}
	return out
}

// dim reads one size expression: "100% - 4px", "100%c", "fill", "default", 20.
// pct is the parent's size on that axis, kids the children's extent (computed on demand).
func dim(v any, pct float64, kids func() float64, def float64) (float64, bool) {
	return dimS(v, pct, kids, def, 1)
}

// dimS is dim with fixed pixel sizes scaled by sc (the small layout).
// dimSpacer puts spaces around a size's signs (made once: building a Replacer is not cheap).
var dimSpacer = strings.NewReplacer("+", " + ", "-", " - ")

func dimS(v any, pct float64, kids func() float64, def float64, sc float64) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t * sc, true
	case string:
		s := strings.TrimSpace(t)
		if s == "fill" {
			return 0, false
		}
		if s == "default" || s == "" {
			return def, true
		}
		total, sign, terms := 0.0, 1.0, 0
		for _, tok := range strings.Fields(dimSpacer.Replace(s)) {
			switch tok {
			case "+":
				sign = 1
				continue
			case "-":
				sign = -1
				continue
			}
			var x float64
			switch {
			case strings.HasSuffix(tok, "%cm"), strings.HasSuffix(tok, "%c"):
				f, _ := strconv.ParseFloat(strings.TrimRight(tok, "%cm"), 64)
				x = f / 100 * kids()
			case strings.HasSuffix(tok, "%sm"), strings.HasSuffix(tok, "%x"), strings.HasSuffix(tok, "%y"), strings.HasSuffix(tok, "%"):
				f, _ := strconv.ParseFloat(strings.TrimRight(tok, "%smxy"), 64)
				x = f / 100 * pct
			case strings.HasSuffix(tok, "px"):
				x, _ = strconv.ParseFloat(strings.TrimSuffix(tok, "px"), 64)
				x *= sc
			default:
				continue // a dangling number (no % or px) adds no term (ui::parseLayoutAxis)
			}
			total += sign * x
			terms++
		}
		if terms == 0 {
			return def, true // no term: as "default"
		}
		return total, true
	}
	return def, true
}

// size sets n.w, n.h for a parent of pw x ph. fillW/fillH: the size a "fill" gets.
func (b *uiBuild) size(n *uiInst, pw, ph float64) {
	sz, _ := b.val(n, "size").([]any)
	var sx, sy any = "100%", "100%"
	if n.typ == "label" {
		sx, sy = "default", "default"
	}
	if len(sz) == 2 {
		sx, sy = sz[0], sz[1]
	}
	tw, th := 0.0, 0.0
	if n.typ == "label" {
		tw, th = labelSize(b.labelText(n), -1, withFace(b.small(), b.lib.letters))
	}
	kidsW := func() float64 { return b.sideExtent(n, 0, sx, pw, ph) }
	kidsH := func() float64 { return b.sideExtent(n, 1, sy, pw, ph) }
	defW, defH := pw, ph
	if n.typ == "label" {
		defW, defH = tw, th
	} else if n.typ == "grid" {
		defW, defH = kidsW(), kidsH() // a grid's default size is its items'
	}
	w, okw := dimS(sx, pw, kidsW, defW, b.scale)
	if !okw {
		w = pw
	}
	if ms, ok := b.val(n, "max_size").([]any); ok && len(ms) == 2 && b.data.engine() {
		// The widest the control is (a label wraps there).
		if mw, ok := dimS(ms[0], pw, kidsW, w, b.scale); ok && mw < w {
			w = mw
		}
	}
	n.w = w
	if n.typ == "label" {
		if s, ok := sy.(string); ok && (s == "default" || strings.HasSuffix(s, "%c")) {
			_, th = labelSize(b.labelText(n), w, withFace(b.small(), b.lib.letters))
			defH = th
		}
	}
	h, okh := dimS(sy, ph, kidsH, defH, b.scale)
	if !okh {
		h = ph
	}
	n.h = h
	if ms, ok := b.val(n, "min_size").([]any); ok && len(ms) == 2 && b.data.engine() {
		// The smallest the control is (a one-line option's row, a text box's text).
		if mw, ok := dimS(ms[0], pw, kidsW, 0, b.scale); ok && mw > n.w {
			n.w = mw
		}
		if mh, ok := dimS(ms[1], ph, kidsH, 0, b.scale); ok && mh > n.h {
			n.h = mh
		}
	}
	if n.w < 0 {
		n.w = 0
	}
	if n.h < 0 {
		n.h = 0
	}
}

// extent is how far the children reach on an axis (0 x, 1 y): the sum along a stack panel's
// axis, else the biggest child.
func (b *uiBuild) extent(n *uiInst, axis int, pw, ph float64) float64 {
	along := n.typ == "stack_panel" && (axis == 1) == (b.orientation(n) == "vertical")
	total := 0.0
	if n.typ == "grid" {
		// A grid's items in rows of its columns: as wide as a row, as high as its rows.
		cols := 1
		if gd, ok := b.val(n, "grid_dimensions").([]any); ok && len(gd) == 2 {
			c, _ := gd[0].(float64)
			cols = max(1, int(c))
		}
		kids := b.shown(n.kids)
		cell := 0.0
		for _, k := range kids {
			save := *k
			b.size(k, 0, 0)
			if axis == 1 {
				cell = max(cell, k.h)
			} else {
				cell = max(cell, k.w)
			}
			k.w, k.h = save.w, save.h
		}
		if axis == 1 {
			return cell * float64((len(kids)+cols-1)/cols)
		}
		return cell * float64(min(cols, len(kids)))
	}
	for _, k := range b.shown(n.kids) {
		save := *k
		if axis == 1 && b.data.engine() {
			b.size(k, n.w, 0) // the width the children have (n's, set before its height): labels wrap in it
		} else {
			b.size(k, 0, 0)
		}
		s := k.w
		if axis == 1 {
			s = k.h
		}
		k.w, k.h = save.w, save.h
		if along {
			total += s
		} else if s > total {
			total = s
		}
	}
	return total
}

func (b *uiBuild) orientation(n *uiInst) string {
	o, _ := b.val(n, "orientation").(string)
	if o == "" {
		return "vertical"
	}
	return o
}

func anchorPoint(a string, w, h float64) (float64, float64) {
	switch a {
	case "top_left":
		return 0, 0
	case "top_middle":
		return w / 2, 0
	case "top_right":
		return w, 0
	case "left_middle":
		return 0, h / 2
	case "right_middle":
		return w, h / 2
	case "bottom_left":
		return 0, h
	case "bottom_middle":
		return w / 2, h
	case "bottom_right":
		return w, h
	}
	return w / 2, h / 2
}

// layoutKids sizes and places n's children inside n (already placed).
func (b *uiBuild) layoutKids(n *uiInst) {
	if n.typ == "jk_slider" {
		defer b.placeSlider(n)
	}
	if n.modal {
		defer func() { b.modal = &[4]float64{n.x, n.y, n.w, n.h} }()
	}
	kids := b.shown(n.kids)
	if n.typ == "jk_scroll" && n.bg != nil && n.bg.visible {
		bg := n.bg
		b.size(bg, n.w, n.h)
		bg.x, bg.y, bg.clip = n.x, n.y, n.clip
		b.layoutKids(bg)
	}
	if n.typ == "jk_scroll" && len(kids) == 1 {
		c := kids[0]
		bar := 0.0
		if ss, ok := n.vs()["$scroll_size"].([]any); ok && len(ss) == 2 {
			bar, _ = dimS(subst(ss[0], n.vs(), 0), n.w, func() float64 { return 0 }, 0, b.scale)
		}
		b.size(c, n.w-bar, n.h)
		if c.h < n.h {
			c.h = n.h
		}
		c.x, c.y = n.x, n.y
		step := 0
		if b.data.Scroll != nil {
			step = b.data.Scroll[n.key]
		}
		maxOff := c.h - n.h
		off := float64(step)
		if off > maxOff {
			off = math.Max(0, maxOff)
		}
		c.y -= off
		n.scrollY = off
		c.clip = &[4]float64{n.x, n.y, n.w, n.h}
		b.layoutKids(c)
		return
	}
	if n.typ == "grid" {
		cols := 1
		if gd, ok := b.val(n, "grid_dimensions").([]any); ok && len(gd) == 2 {
			c, _ := gd[0].(float64)
			cols = max(1, int(c))
		}
		for i, k := range kids {
			b.size(k, n.w/float64(cols), n.h)
			k.x = n.x + float64(i%cols)*k.w
			k.y = n.y + float64(i/cols)*k.h
			if k.clip == nil {
				k.clip = n.clip
			}
			b.layoutKids(k)
		}
		return
	}
	if n.typ == "stack_panel" {
		vertical := b.orientation(n) == "vertical"
		used, fills := 0.0, 0
		for _, k := range kids {
			sz, _ := b.val(k, "size").([]any)
			axis := 0
			if vertical {
				axis = 1
			}
			if len(sz) == 2 {
				if s, ok := sz[axis].(string); ok && strings.TrimSpace(s) == "fill" {
					fills++
					continue
				}
			}
			b.size(k, n.w, n.h)
			if vertical {
				used += k.h
			} else {
				used += k.w
			}
		}
		rest := n.h - used
		if !vertical {
			rest = n.w - used
		}
		fill := 0.0
		if fills > 0 && rest > 0 {
			fill = rest / float64(fills)
		}
		cur := 0.0
		start := b.stackStart(n)
		for _, k := range kids {
			// A percentage is of the stack's own length; only "fill" takes the rest.
			if vertical {
				b.size(k, n.w, n.h)
				if isFill(b, k, 1) {
					k.h = fill
				}
			} else {
				b.size(k, n.w, n.h)
				if isFill(b, k, 0) {
					k.w = fill
				}
			}
			ox, oy := b.offset(k, n.w, n.h)
			if vertical {
				fx, _ := anchorPoint(b.anchor(k, "anchor_from"), n.w, 0)
				tx, _ := anchorPoint(b.anchor(k, "anchor_to"), k.w, 0)
				if start {
					fx, tx = 0, 0
				}
				k.x, k.y = n.x+fx-tx+ox, n.y+cur+oy
				cur += k.h
			} else {
				_, fy := anchorPoint(b.anchor(k, "anchor_from"), 0, n.h)
				_, ty := anchorPoint(b.anchor(k, "anchor_to"), 0, k.h)
				if start {
					fy, ty = 0, 0
				}
				k.x, k.y = n.x+cur+ox, n.y+fy-ty+oy
				cur += k.w
			}
			k.clip = n.clip
			b.layoutKids(k)
		}
		return
	}
	for _, k := range kids {
		b.size(k, n.w, n.h)
		b.siblingWidth(k, kids, n)
		fx, fy := anchorPoint(b.anchor(k, "anchor_from"), n.w, n.h)
		tx, ty := anchorPoint(b.anchor(k, "anchor_to"), k.w, k.h)
		ox, oy := b.offset(k, n.w, n.h)
		k.x, k.y = n.x+fx-tx+ox, n.y+fy-ty+oy
		if k.clip == nil {
			k.clip = n.clip
		}
		b.layoutKids(k)
	}
}

func isFill(b *uiBuild, k *uiInst, axis int) bool {
	sz, _ := b.val(k, "size").([]any)
	if len(sz) != 2 {
		return false
	}
	s, ok := sz[axis].(string)
	return ok && strings.TrimSpace(s) == "fill"
}

func (b *uiBuild) anchor(n *uiInst, key string) string {
	s, _ := b.val(n, key).(string)
	if s == "" {
		return "center"
	}
	return s
}

func (b *uiBuild) offset(n *uiInst, pw, ph float64) (float64, float64) {
	o, _ := b.val(n, "offset").([]any)
	if len(o) != 2 {
		return 0, 0
	}
	zero := func() float64 { return 0 }
	x, _ := dimS(o[0], pw, zero, 0, b.scale)
	y, _ := dimS(o[1], ph, zero, 0, b.scale)
	return x, y
}

func (b *uiBuild) labelText(n *uiInst) string {
	t, _ := b.val(n, "text").(string)
	if strings.HasPrefix(t, "#") {
		if v, ok := n.props[t]; ok {
			return v
		}
		return b.globals[t] // a global property named without a binding of its own
	}
	return t
}

// ---- output ----

type uiDraw struct {
	layer, order int
	op           int
}

func (b *uiBuild) emit(n *uiInst, out *DrawList, layer int, acc *[]uiDraw) {
	if acc == nil {
		var list []uiDraw
		b.emit(n, out, layer, &list)
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].layer != list[j].layer {
				return list[i].layer < list[j].layer
			}
			return list[i].order < list[j].order
		})
		for _, d := range list {
			out.Ops = append(out.Ops, d.op)
		}
		return
	}
	if !n.visible {
		return
	}
	if n.ctl != nil && jsonui.EffAlpha(n.ctl) <= 0 {
		// Bedrock draws a control at alpha 0 (and everything under it) fully transparent.
		return
	}
	if n.modal {
		start := len(out.Texts)
		defer func() { b.modalTexts = [2]int{start, len(out.Texts)} }()
	}
	layer += n.layer
	inClip := func(y, h float64) bool {
		if n.clip == nil || b.data.seenAll {
			return true
		}
		c := n.clip
		return y >= c[1]-0.5 && y+h <= c[1]+c[3]+0.5
	}
	// cut is the part of the control the scrolling panel shows (y, h), when it cuts it.
	cut := func(y, h float64) (float64, float64, bool) {
		if n.clip == nil || b.data.seenAll {
			return y, h, true
		}
		c := n.clip
		y0, y1 := math.Max(y, c[1]), math.Min(y+h, c[1]+c[3])
		return y0, y1 - y0, y1-y0 >= 2
	}
	// Outside a clips_children panel nothing is drawn: item icons and texts too, which cannot be
	// cut (a picture of the pack's is, spriteVariant), so they are drawn when they are mostly in.
	var box *[4]float64
	if n.ctl != nil && b.data.Side == nil && !b.data.seenAll {
		box = b.staticClip(n, b.scale)
	}
	inBox := func(x, y, w, h float64) bool {
		if box == nil || w <= 0 || h <= 0 {
			return true
		}
		iw, ih := math.Min(x+w, box[2])-math.Max(x, box[0]), math.Min(y+h, box[3])-math.Max(y, box[1])
		return iw >= w*0.6 && ih >= h*0.6
	}
	switch n.typ {
	case "image":
		func() {
			tex, _ := b.val(n, "texture").(string)
			if strings.HasPrefix(tex, "#") {
				tex = n.props[tex]
			}
			if t, ok := n.props["#texture"]; ok && (tex == "" || strings.HasPrefix(tex, "#")) {
				tex = t
			}
			tex = strings.ToLower(trimPicExt(tex))
			if tex == "" || tex == "loading" || n.w < 1 || n.h < 1 {
				return
			}
			y, h := n.y, n.h
			if !inClip(n.y, n.h) {
				// The client cuts a picture the scrolling panel cuts: a nine-slice (a row's
				// frame) is drawn as far as it shows; other pictures only whole.
				t := b.lib.textures[tex]
				cy, ch, ok := cut(n.y, n.h)
				if t == nil || !t.isNine || !ok {
					return
				}
				y, h = cy, ch
			}
			if b.lib.textures[tex] == nil && tex != strings.ToLower(seenPic) {
				if !strings.HasPrefix(tex, "textures/items/") && !strings.HasPrefix(tex, "textures/blocks/") {
					out.miss("texture " + tex)
					return
				}
			}
			var tint uint32
			if c, ok := b.val(n, "color").([]any); ok && len(c) >= 3 {
				for _, v := range c[:3] {
					f, _ := v.(float64)
					tint = tint<<8 | uint32(max(0, min(255, round(f*255))))
				}
				if tint == 0xFFFFFF {
					tint = 0
				} else if tint == 0 {
					tint = 0x010101 // black: 0 means none
				}
			}
			if b.data.Side != nil {
				if tex = b.sideTexture(n, tex, out); tex == "" {
					return
				}
			}
			x, w := n.x, n.w
			if t := b.lib.textures[tex]; t != nil && !t.isNine && y == n.y && h == n.h {
				x, y, w, h = keepRatio(b, n, tex, x, y, w, h)
			}
			if b.lib.textures[tex] == nil && !inBox(x, y, w, h) {
				return
			}
			if n.ctl != nil && b.data.Side == nil {
				var ok bool
				if tex, x, y, w, h, ok = b.spriteVariant(n, tex, x, y, w, h); !ok {
					return
				}
			}
			out.Images = append(out.Images, picture(tex, x, y, w, h, tint))
			*acc = append(*acc, uiDraw{layer, len(*acc), len(out.Images) - 1})
			if b.data.seenAll && tex == seenPic {
				if step := b.framePart(n); step != "" { // the part of an animated button picture
					out.Images = append(out.Images, picture(variantKey(seenPic, step), x, y, w, h, 0))
				}
			}
			return
		}()
	case "label":
		func() {
			t := DropUnassigned(b.labelText(n))
			if !visibleText(t) || !inClip(n.y, 8) {
				return
			}
			if f, ok := b.val(n, "font_scale_factor").(float64); ok && f <= 0 {
				return // a label at scale 0: Bedrock draws nothing (a button's name kept as data)
			}
			col := [3]float64{1, 1, 1}
			if c, ok := b.val(n, "color").([]any); ok && len(c) >= 3 {
				for i := 0; i < 3; i++ {
					col[i], _ = c[i].(float64)
				}
			}
			shadow, _ := b.val(n, "shadow").(bool)
			align := 0
			switch s, _ := b.val(n, "text_alignment").(string); s {
			case "center":
				align = 1
			case "right":
				align = 2
			}
			// The label's own font scale with the screen's: a label at half size (a long text in a
			// small box) is the small text, and its lines stop at its box (Bedrock clips them).
			size := b.small()
			if f, ok := b.val(n, "font_scale_factor").(float64); ok && f > 0 && f != 1 {
				switch eff := f * b.scale; {
				case eff < 0.85:
					size = textSmall
				case eff > 1.15:
					size = textLarge
				default:
					size = textNormal
				}
			}
			if b.data.Side == nil {
				size = withFace(size, b.lib.letters)
			}
			lines := wrapText(t, n.w, size)
			lh := float64(sizedLineHeight(size))
			if n.lines != nil {
				// One text path: the engine's lines (words, hyphens, ellipsis, max lines and
				// § formats as the layout measured them) at the engine's line step.
				lh = n.lineStep
				lines = lines[:0:0]
				for _, l := range n.lines {
					lines = append(lines, DropUnassigned(l))
				}
			} else if n.h > 0 {
				if most := int((n.h + 1) / lh); most >= 1 && len(lines) > most {
					// As many lines as the game shows in this box, closer together if they must.
					if n.least > most {
						most = min(len(lines), n.least+1)
						lh = max(float64(textHeight(size)+1), n.h/float64(most))
					}
					lines = lines[:min(most, len(lines))]
				}
			}
			if b.data.Side != nil {
				lines = b.sideLines(n, lines)
			}
			top := 0.0
			if f, _ := b.val(n, "font_type").(string); strings.EqualFold(f, "MinecraftTen") {
				if n.h > 0 && len(lines) > 0 {
					top = 0.28 * n.h / float64(len(lines)) // the room that font leaves over its capitals
				}
				if b.lib.ten != 0 && b.data.Side == nil {
					var over float64
					lines, size, over = tenLabel(lines, size, b.lib.ten)
					top -= over
				} else {
					lines = tenLines(lines, int(n.w+0.5), size)
				}
			}
			for i, line := range lines {
				y := n.y + top + float64(i)*lh
				if !inClip(y, 8) {
					continue
				}
				if box != nil {
					lw := float64(textWidth(line, size))
					lx := n.x
					switch align {
					case 1:
						lx += (n.w - lw) / 2
					case 2:
						lx += n.w - lw
					}
					if y < box[1]-2 || y+8 > box[3]+2 || lx >= box[2] || lx+lw <= box[0] {
						continue
					}
				}
				var pics []lineGlyph
				if b.data.Side == nil {
					line, pics = b.lib.lineGlyphs(line, size)
				}
				for _, g := range pics {
					x := n.x + float64(g.x)
					switch align {
					case 1:
						x += math.Trunc((n.w - float64(textWidth(line, size))) / 2)
					case 2:
						x += n.w - float64(textWidth(line, size))
					}
					out.Images = append(out.Images, picture(g.tex, x, y, float64(g.w), float64(g.h), 0))
					*acc = append(*acc, uiDraw{layer, len(*acc), len(out.Images) - 1})
				}
				out.Texts = append(out.Texts, DrawText{X: round(n.x), Y: round(y), W: round(n.w), Text: line, Color: col, Shadow: shadow, Align: align, Size: size, HUD: b.data.Side != nil})
				*acc = append(*acc, uiDraw{layer, len(*acc), -len(out.Texts)})
			}
			return
		}()
	case "jk_item":
		if b.data.ItemTexture != nil && inClip(n.y, n.h) && inBox(n.x, n.y, n.w, n.h) {
			if v, err := strconv.ParseFloat(strings.TrimSpace(n.props["#jk_item"]), 64); err == nil && v > 0 {
				if tex := b.data.ItemTexture(int(v)); tex != "" {
					out.Images = append(out.Images, picture(strings.ToLower(tex), n.x, n.y, n.w, n.h, 0))
					*acc = append(*acc, uiDraw{layer, len(*acc), len(out.Images) - 1})
				}
			}
		}
	case "button":
		if hy, hh, ok := cut(n.y, n.h); ok {
			pressed, _ := n.vs()["$pressed_button_name"].(string)
			if s, ok := b.val(n, "$pressed_button_name").(string); ok {
				pressed = s
			}
			if pressed == "" {
				// A button that names its action in its own mappings (button_mappings: a
				// "pressed" mapping to button.form_button_click), as packs' own buttons do.
				if ms, ok := b.val(n, "button_mappings").([]any); ok {
					for _, m := range ms {
						if mm, ok := m.(map[string]any); ok {
							if to, _ := mm["to_button_id"].(string); to != "" && (mm["mapping_type"] == "pressed" || pressed == "") {
								pressed = to
							}
						}
					}
				}
			}
			coll := n.coll
			if ci, ok := b.val(n, "collection_index").(float64); ok && ci >= 0 {
				coll = int(ci) // a button placed for one entry of the collection by hand
			}
			h := hitAt(n.x, hy, n.w, hh, -1)
			switch {
			case (pressed == "button.form_button_click" || pressed == "button.student_button") && coll >= 0:
				h.Button = coll
			case pressed == "button.submit_custom_form" && b.data.Custom != nil:
				h.Button = HitSubmit
			case pressed == "button.menu_exit" || pressed == "button.menu_cancel" || pressed == "button.menu_close":
				h.Button = HitClose
			}
			if h.Button != -1 {
				out.Hits = append(out.Hits, h)
			}
		}
	case "jk_toggle":
		if inClip(n.y, n.h) {
			h := hitAt(n.x, n.y, n.w, n.h, HitToggle)
			h.Key = n.toggle
			if n.radio {
				h.Arg = 1
			}
			if n.act != "" {
				h = DrawHit{X: h.X, Y: h.Y, W: h.W, H: h.H, Button: HitElement, Key: n.act, Arg: n.elem, Val: n.actVal}
			}
			out.Hits = append(out.Hits, h)
		}
	case "jk_slider":
		if inClip(n.y, n.h) {
			b.emitSlider(n, out, layer, acc)
		}
	case "edit_box":
		if n.elem >= 0 && inClip(n.y, n.h) {
			h := hitAt(n.x, n.y, n.w, n.h, HitElement)
			h.Key, h.Arg = "text", n.elem
			out.Hits = append(out.Hits, h)
		}
	case "jk_scroll":
		if n.bg != nil {
			b.emit(n.bg, out, layer, acc)
		}
		scrolled := n.kids
		if n.content != nil {
			scrolled = []*uiInst{n.content}
		}
		for _, k := range scrolled {
			if k.visible && k.h > n.h+1 {
				// Arrows at the right edge: up when scrolled, down when there is more.
				x := round(n.x + n.w - 9)
				if n.scrollY > 0 {
					out.Hits = append(out.Hits, DrawHit{X: x, Y: round(n.y), W: 9, H: 9, Button: HitScroll, Key: n.key, Arg: -1})
					out.Texts = append(out.Texts, DrawText{X: x + 2, Y: round(n.y) + 1, W: 7, Text: "▲", Color: [3]float64{1, 1, 1}, Shadow: true})
					*acc = append(*acc, uiDraw{layer + 100, len(*acc), -len(out.Texts)})
				}
				if n.scrollY+n.h < k.h-1 {
					out.Hits = append(out.Hits, DrawHit{X: x, Y: round(n.y + n.h - 9), W: 9, H: 9, Button: HitScroll, Key: n.key, Arg: 1})
					out.Texts = append(out.Texts, DrawText{X: x + 2, Y: round(n.y+n.h) - 9, W: 7, Text: "▼", Color: [3]float64{1, 1, 1}, Shadow: true})
					*acc = append(*acc, uiDraw{layer + 100, len(*acc), -len(out.Texts)})
				}
			}
		}
	}
	for _, k := range n.kids {
		b.emit(k, out, layer, acc)
	}
}

func (dl *DrawList) miss(what string) {
	for _, m := range dl.Missing {
		if m == what {
			return
		}
	}
	if len(dl.Missing) < 20 {
		dl.Missing = append(dl.Missing, what)
	}
}

func round(f float64) int { return int(math.Floor(f + 0.5)) }

// finish moves everything so the drawn part starts at 0, 0 and sets its size.
func (dl *DrawList) finish() {
	minX, minY, maxX, maxY := math.MaxInt32, math.MaxInt32, math.MinInt32, math.MinInt32
	grow := func(x, y, w, h int) {
		minX, minY = min(minX, x), min(minY, y)
		maxX, maxY = max(maxX, x+w), max(maxY, y+h)
	}
	for _, im := range dl.Images {
		if im.W > 0 && im.H > 0 {
			grow(im.X, im.Y, im.W, im.H)
		}
	}
	for _, t := range dl.Texts {
		grow(t.X, t.Y, max(t.W, 1), 9)
	}
	if minX > maxX {
		return
	}
	for i := range dl.Images {
		dl.Images[i].move(-minX, -minY)
	}
	for i := range dl.Texts {
		dl.Texts[i].X -= minX
		dl.Texts[i].Y -= minY
	}
	for i := range dl.Hits {
		dl.Hits[i].X -= minX
		dl.Hits[i].Y -= minY
	}
	dl.W, dl.H = maxX-minX, maxY-minY
	dl.X0, dl.Y0 = minX, minY
}

// vs is the instance's variables.
func (n *uiInst) vs() map[string]any {
	if n.vars == nil && n.ctl != nil {
		n.vars = n.ctl.Scope()
	}
	return n.vars
}

// uiPictureFiles are a pack's files an image control may show: everything under textures/, and
// the pictures anywhere else in the pack (with their .json next to them), as the client takes
// any path in the pack ("pokedrock/ui/start_data").
func uiPictureFiles(s *Source) []string {
	var out []string
	for _, n := range s.Files("") {
		ext := path.Ext(n)
		if picRank(ext) < 0 && ext != ".json" {
			continue
		}
		if !strings.HasPrefix(n, "textures/") {
			if ext == ".json" {
				k := strings.TrimSuffix(n, ext)
				found := false
				for _, e := range picExts {
					if _, ok := s.File(k + e); ok {
						found = true
						break
					}
				}
				if !found {
					continue
				}
			} else if n == "pack_icon.png" {
				continue
			}
		}
		out = append(out, n)
	}
	return out
}

// keepRatio is where a picture without nine-slice is drawn in its rect. keep_ratio is on by
// default (_populateSpriteComponent): SpriteComponent::_drawKeepRatio scales the picture's
// uv_size (the whole picture when none is given) by the smaller of the two axis ratios and
// centres it, unless both ratios already match. fill: true (SpriteComponent::_drawFilled) covers
// the rect and cuts the overhang from the picture, and a tiled picture repeats: both keep the rect.
func keepRatio(b *uiBuild, n *uiInst, tex string, x, y, w, h float64) (float64, float64, float64, float64) {
	if v, ok := b.val(n, "keep_ratio").(bool); ok && !v {
		return x, y, w, h
	}
	if f, _ := b.val(n, "fill").(bool); f {
		return x, y, w, h
	}
	if t := b.val(n, "tiled"); t != nil && t != false {
		return x, y, w, h
	}
	var tw, th float64
	if uv, ok := b.val(n, "uv_size").([]any); ok && len(uv) == 2 {
		tw, _ = uv[0].(float64)
		th, _ = uv[1].(float64)
	} else if iw, ih, ok := (engineTextures{b.lib}).Size(tex); ok {
		tw, th = float64(iw), float64(ih)
	}
	if tw <= 0 || th <= 0 || w <= 0 || h <= 0 {
		return x, y, w, h
	}
	sx, sy := w/tw, h/th
	if math.Abs(sx-sy) <= 1.1920929e-07 {
		return x, y, w, h
	}
	s := math.Min(sx, sy)
	dw, dh := s*tw, s*th
	return x + (w-dw)*0.5, y + (h-dh)*0.5, dw, dh
}
