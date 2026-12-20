package javapack

import (
	"os"
	"strings"
	"testing"
)

// TestHudViewPacks builds real packs' HUDs on the engine and reports, for each marker the old
// file scan finds and for a plain text, whether the client shows a title, subtitle or action
// bar holding it.
//
//	DELTA_HUD_PACKS  pack folders, separated by ;
//	DELTA_UI_GAME    the game's resource pack
func TestHudViewPacks(t *testing.T) {
	list, gameDir := os.Getenv("DELTA_HUD_PACKS"), os.Getenv("DELTA_UI_GAME")
	if list == "" || gameDir == "" {
		t.Skip("DELTA_HUD_PACKS and DELTA_UI_GAME not set")
	}
	game, err := ReadDir(gameDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range strings.Split(list, ";") {
		src, err := ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		packs := []*Source{src}
		v := NewHudView(packs, game)
		markers, _ := HudOf(packs)
		t.Logf("%s: view %v, markers %q", dir, v != nil, markers)
		if v == nil {
			continue
		}
		if res, err := Convert(&Input{Packs: packs, GameUI: game}); err == nil && res.HudOverlay != nil {
			ov := res.HudOverlay
			t.Logf("  overlay: engine %v, helper %v, %d elements, report %q", ov.Engine, ov.Perlin, len(ov.Elems), ov.Report)
			for _, m := range append([]string{""}, markers...) {
				g := HudGlobals{"#hud_title_text_string": m + "12;34"}
				var shown []string
				vals := ov.eng.overlay(g, ov.Perlin)
				for _, e := range ov.Elems {
					if hv := vals[e.Path]; hv.Shown {
						shown = append(shown, e.Name+"="+strings.ReplaceAll(hv.Text, "\n", "|"))
					}
				}
				t.Logf("  overlay with title %q: %d shown %q", m+"12;34", len(shown), shown)
			}
		}
		texts := append([]string{"Hello there"}, markers...)
		for _, m := range markers {
			texts = append(texts, m+"12;34")
		}
		for _, txt := range texts {
			var out []string
			for _, k := range []string{HudTitle, HudSubtitle, HudActionbar} {
				ok, shown := v.Shown(k, txt)
				out = append(out, k+"="+map[bool]string{true: "shown " + strings.ReplaceAll(shown, "\n", "|"), false: "hidden"}[ok])
			}
			t.Logf("  %q: %s", txt, strings.Join(out, ", "))
		}
	}
}
