package javapack

import (
	"os"
	"testing"
)

// TestCustomFormPack draws a custom form with toggles, sliders, a dropdown (closed and open) and
// text boxes on testdata/customform_pack, a pack that gives the game's custom form a background
// of its own. It needs the game's resource pack (DELTA_UI_GAME); with the delta-jsonui helper
// (DELTA_JSONUI_HELPER) the screen is laid out by it, else by the Go engine.
func TestCustomFormPack(t *testing.T) {
	gameDir := os.Getenv("DELTA_UI_GAME")
	if gameDir == "" {
		t.Skip("DELTA_UI_GAME (the game's resource pack) not set")
	}
	pack, err := ReadDir("testdata/customform_pack")
	if err != nil {
		t.Fatal(err)
	}
	game, err := ReadDir(gameDir)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Convert(&Input{Packs: []*Source{pack}, DrawScreens: true, FormIcons: true, GameUI: game})
	if err != nil || res.Draw == nil {
		t.Fatalf("no drawn screens: %v", err)
	}
	els := []FormElementIn{
		{Type: "header", Text: "Farm"},
		{Type: "toggle", Text: "Auto harvest", On: true},
		{Type: "toggle", Text: "Water by hand"},
		{Type: "slider", Text: "Speed", Min: 1, Max: 10, Step: 1, Value: 4},
		{Type: "step_slider", Text: "Season", Options: []string{"Spring", "Summer"}, Index: 1},
		{Type: "dropdown", Text: "Crop", Options: []string{"Wheat", "Carrots", "Potatoes"}, Index: 2},
		{Type: "input", Text: "Name", Placeholder: "Farm name"},
	}
	for _, open := range []int{0, 6} {
		dl, ok := res.Draw.LayoutForm(&DrawData{Title: "Farm Settings", Custom: els, Open: open})
		if !ok {
			t.Fatalf("open=%d: not drawn: %v", open, dl.Missing)
		}
		acts := map[string]int{}
		for _, h := range dl.Hits {
			if h.Button == HitElement {
				acts[h.Key]++
			}
		}
		// While the list is open, a click elsewhere closes it (every other area opens/closes).
		if (open == 0 && acts["toggle"] < 2) || len(dl.Texts) < 5 {
			t.Errorf("open=%d: %d texts, click areas %v", open, len(dl.Texts), acts)
		}
		if open > 0 && acts["pick"] < 3 {
			t.Errorf("open dropdown: option click areas %v", acts)
		}
	}
}
