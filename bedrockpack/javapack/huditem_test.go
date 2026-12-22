package javapack

import (
	"strings"
	"testing"

	"github.com/ezchr/delta/bedrockpack/jsonui"
)

func TestPerlinToggleDefault(t *testing.T) {
	in := `"$toggle_property_bag|default": {
      "#toggle_state": true
    }, "x": {"#toggle_state": true}`
	want := strings.Replace(in, "true", `"$toggle_default_state"`, 1)
	if got := string(perlinToggleDefault([]byte(in))); got != want {
		t.Errorf("got %s", got)
	}
}

func TestHudItem(t *testing.T) {
	ctl := func(item string) *jsonui.Control {
		return &jsonui.Control{Name: "i", Type: "custom", Alpha: 1, Bag: map[string]any{"#item_name": item},
			Props: map[string]any{"renderer": "inventory_item_renderer"}}
	}
	ui := &hudUI{b: &builder{in: &Input{}}, ov: &HudOverlay{}}
	for _, n := range []string{"minecraft:clock", "minecraft:diamond", "minecraft:stone", "", "minecraft:no_such_item"} {
		ui.item(ctl(n), lin{}, lin{}, lin{0, 16}, lin{0, 16}, 0)
	}
	es := ui.ov.Elems
	if len(es) != 3 || len(ui.ov.Report) != 2 {
		t.Fatalf("%d elements, report %q", len(es), ui.ov.Report)
	}
	if len(es[0].Files) != 64 || es[0].Moving != "clock" || es[1].Files[0] != "item/diamond" || es[2].Files[0] != "block/stone" {
		t.Errorf("elements %+v", es)
	}
	if g, adv := es[0].frame(HudGlobals{HudFrameKey("clock"): "3"}); g != string(rune(0xE003)) || adv != 16 {
		t.Errorf("frame %q %d", g, adv)
	}
	if gamePicture("textures/items/iron_ingot") != "item/iron_ingot" || gamePicture("textures/ui/nope") != "" {
		t.Error("game pictures")
	}
	if len(hudItemFiles("compass")) != 32 || len(hudItemFiles("recovery_compass")) != 32 {
		t.Error("no compass pictures")
	}
}
