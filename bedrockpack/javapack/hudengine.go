package javapack

import (
	"strings"
	"sync"
	"sync/atomic"

	"github.com/ezchr/delta/bedrockpack/jsonui"
)

// HudView answers, for a title, subtitle or action bar text the server sends, what the Bedrock
// client shows of it with the packs' HUD: the game's hud_screen with the packs' changes, built
// once on the JSON UI engine, given the text as the client gives it (#hud_title_text_string,
// #hud_subtitle_text_string, #hud_actionbar_text_string, and the title and action bar
// factories' controls made as the HUD's controller makes them), its bindings run, and the
// labels of what the factories made read back. However a pack hides or changes the game's
// title (a $variable, a view binding, a modification, a factory of its own, a copy of the text
// under another name), the answer is the engine's, not a guess from the pack's files.
//
// What the engine cannot settle: animations (fades, a title's stay time) are not played, so a
// title is shown or not as it is once its controls are made; hover and focus do not apply.
type HudView struct {
	once    sync.Once
	sources func() ([]*Source, *Source)
	off     bool // no pack changes the HUD, or no game pack: every text shown
	ready   atomic.Bool
	mu      sync.Mutex
	s       *jsonui.Screen
	vals    map[string]any
	// plib: the HUD is laid out on the layout helper (hud_perlin.go); the Go engine's screen s
	// is the fallback when the helper fails, built then (goScreen): its definitions are a good
	// part of what a pack takes in memory.
	plib    *uiLib
	cache   map[[2]string]hudShown
	ovCache map[string]map[string]HudVal
	built   bool
	makeGo  func() *jsonui.Screen
}

// goScreen is the Go engine's screen, built the first time (nil when it cannot be built). The
// caller holds v.mu.
func (v *HudView) goScreen() *jsonui.Screen {
	if v.makeGo != nil {
		v.s, v.makeGo = v.makeGo(), nil
	}
	return v.s
}

type hudShown struct {
	shown bool
	text  string
}

// Kinds of HUD text, as HudView.Shown takes them.
const (
	HudTitle     = "title"
	HudSubtitle  = "subtitle"
	HudActionbar = "actionbar"
)

// lazyHudView is a HudView built the first time it is asked, from the packs sources gives.
func lazyHudView(sources func() ([]*Source, *Source)) *HudView {
	return &HudView{sources: sources}
}

// NewHudView builds the packs' HUD on the engine; nil when no pack changes the HUD or the
// game's own pack (which the HUD builds on) is not given.
func NewHudView(packs []*Source, game *Source) *HudView {
	v := &HudView{}
	if !v.build(packs, game) {
		return nil
	}
	v.ready.Store(true)
	return v
}

// Ready reports whether the HUD is built on the engine (Shown answers without waiting) and
// a pack changes it.
func (v *HudView) Ready() bool { return v != nil && v.ready.Load() }

// HudView is the packs' HUD on the engine (built when first asked).
func (r *Result) HudView() *HudView { return r.hud }

func (v *HudView) build(packs []*Source, game *Source) bool {
	if game == nil || !packsChangeHud(packs) {
		return false
	}
	v.plib = perlinHudLib(game, packs)
	v.vals, v.cache = map[string]any{}, map[[2]string]hudShown{}
	v.makeGo = func() *jsonui.Screen { return v.buildGo(packs, game) }
	v.built = v.plib != nil || v.goScreen() != nil
	return v.built
}

func (v *HudView) buildGo(packs []*Source, game *Source) *jsonui.Screen {
	lib := loadUILibOn(game, packs)
	defs, _ := lib.engineDefs()
	s := jsonui.NewScreen(defs, jsonui.NewForm(map[string]any{"type": "form"}), uiCanvasW, uiCanvasH)
	s.Data = jsonui.Data{Global: func(name string) (any, bool) {
		x, ok := v.vals[name]
		return x, ok
	}}
	s.Layout = &jsonui.Layout{Fonts: jsonui.Fonts{Default: engineFont{textNormal, 1}, GUIScale: 3, LineH: float64(sizedLineHeight(textNormal))},
		Textures: engineTextures{lib}}
	if err := s.Build("hud.hud_screen"); err != nil {
		return nil
	}
	s.Run(6)
	return s
}

// packsChangeHud reports whether a pack has a ui file of the HUD's or one that reads the HUD's
// texts.
func packsChangeHud(packs []*Source) bool {
	for _, s := range packs {
		for _, n := range s.Files("ui/") {
			if strings.HasSuffix(n, "/hud_screen.json") || n == "ui/hud_screen.json" {
				return true
			}
			if b, ok := s.File(n); ok {
				for _, h := range hudStrings {
					if strings.Contains(string(b), h) {
						return true
					}
				}
			}
		}
	}
	return false
}

// Shown reports whether the client shows a text of this kind (HudTitle, HudSubtitle,
// HudActionbar) where the game shows it, and the text its labels show (the pack may cut a part
// of it off or write it otherwise).
func (v *HudView) Shown(kind, text string) (bool, string) {
	if v == nil {
		return true, text
	}
	if v.sources != nil {
		v.once.Do(func() {
			packs, game := v.sources()
			v.off = !v.build(packs, game)
			v.ready.Store(!v.off)
		})
	}
	if v.off || !v.built {
		return true, text
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	key := [2]string{kind, text}
	if r, ok := v.cache[key]; ok {
		return r.shown, r.text
	}
	r, ok := hudShown{}, false
	if v.plib != nil {
		if r, ok = v.perlinShown(kind, text); !ok {
			v.plib = nil // the helper failed: the Go engine from now on
		}
	}
	if !ok {
		r = v.eval(kind, text)
	}
	if len(v.cache) > 512 {
		v.cache = map[[2]string]hudShown{}
	}
	v.cache[key] = r
	return r.shown, r.text
}

func (v *HudView) eval(kind, text string) hudShown {
	s := v.goScreen()
	if s == nil {
		return hudShown{true, text}
	}
	v.vals["#hud_title_text_string"], v.vals["#hud_subtitle_text_string"], v.vals["#hud_actionbar_text_string"] = "", "", ""
	factory, id := "hud_title_text_factory", "hud_title_text"
	vars := map[string]any{}
	switch kind {
	case HudTitle:
		v.vals["#hud_title_text_string"] = text
	case HudSubtitle:
		v.vals["#hud_subtitle_text_string"] = text
		vars["$subtitle_initially_visible"] = true
	case HudActionbar:
		v.vals["#hud_actionbar_text_string"] = text
		factory, id = "hud_actionbar_text_factory", "hud_actionbar_text"
		vars["$actionbar_text"] = text
	}
	made := s.RequestFactory(factory, id, nil, vars)
	s.InputEvent()
	s.Run(6)
	if len(made) == 0 {
		// No factory of that name: the pack took the game's away, so the text is not shown
		// there.
		return hudShown{}
	}
	var parts []string
	for _, f := range made {
		for _, k := range f.Children {
			if !k.FromFactory {
				continue
			}
			k.Walk(func(c *jsonui.Control) {
				if c.Type != "label" || !shownChain(c) || jsonui.EffAlpha(c) <= 0 {
					return
				}
				// The title's own and the subtitle's own labels: which one is read by which
				// binding does not matter, only the other texts are empty.
				t := s.LabelText(c)
				if visibleText(t) {
					parts = append(parts, t)
				}
			})
		}
	}
	if len(parts) == 0 {
		return hudShown{}
	}
	return hudShown{true, strings.Join(parts, "\n")}
}

// shownChain reports whether a control and every control above it are visible.
func shownChain(c *jsonui.Control) bool {
	for p := c; p != nil; p = p.Parent {
		if !p.Visible {
			return false
		}
	}
	return true
}
