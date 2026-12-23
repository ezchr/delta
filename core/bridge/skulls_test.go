package bridge

import (
	"encoding/base64"
	"strings"
	"testing"

	"delta/core/internal/blocks"

	jitem "github.com/ezchr/go-mcjava/item"
	"github.com/ezchr/go-mcjava/version"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// TestSkinnedHeads: Geyser's skinned head blocks are Java player heads, turned the same way, with the skin.
func TestSkinnedHeads(t *testing.T) {
	const hash = "b908f2b0e2cbfdb0a7645f9cbadffdc0c0d7340be4af33cd8d15028a115171bf"
	name := "geyser_custom:player_skull_" + hash
	prop := func(n string, count int32) map[string]any {
		var v []any
		for i := int32(0); i < count; i++ {
			v = append(v, i)
		}
		return map[string]any{"name": n, "enum": v}
	}
	pal, err := blocks.NewPalette([]protocol.BlockEntry{{Name: name, Properties: map[string]any{
		"properties": []any{prop("geyser_skull:bits_a", 7), prop("geyser_skull:bits_b", 3)}}}}, true)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := soundPlayer(t, version.Newest)
	p.world = newWorld(pal, 0)
	for v, want := range map[int32][2]string{1: {"facing", "north"}, 2: {"facing", "east"}, 5: {"rotation", "0"}, 13: {"rotation", "8"}, 20: {"rotation", "15"}} {
		i, ok := pal.Lookup(name, map[string]any{"geyser_skull:bits_a": v % 7, "geyser_skull:bits_b": v / 7})
		if !ok {
			t.Fatal("no state", v)
		}
		s := pal.Java(i, false)
		b := blocks.JavaBlockOf(s)
		if same, _ := b.With(s, want[0], want[1]); b.Name != map[string]string{"facing": "minecraft:player_wall_head", "rotation": "minecraft:player_head"}[want[0]] || same != s {
			t.Error(v, "is", b.Name, s, "not", want)
		}
		if pal.BlockEntity(i) != "minecraft:skull" {
			t.Error("no block entity")
		}
		m := decodeJavaNBT(t, p.blockEntityNBT(i, "minecraft:skull", nil))
		tex := m["profile"].(map[string]any)["properties"].([]any)[0].(map[string]any)["value"].(string)
		if d, _ := base64.StdEncoding.DecodeString(tex); !strings.Contains(string(d), hash) {
			t.Error("skin:", string(d))
		}
	}
	var js jitem.Stack
	js.Reset()
	setSkull(&js, hash)
	if pr, ok := js.Profile(); !ok || js.ID == javaPaper || len(pr.Properties) != 1 {
		t.Error("item has no skin")
	}
	if blocks.SkullSkin("geyser_custom:player_skull_zz") != "" {
		t.Error("not a texture hash")
	}
}
