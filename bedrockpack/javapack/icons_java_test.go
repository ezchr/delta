package javapack

import "testing"

func TestVanillaIconJavaItem(t *testing.T) {
	for _, n := range []string{"diamond", "stone", "grass_block", "oak_log", "chest", "red_bed", "white_shulker_box", "shulker_box", "ender_chest", "diamond_sword"} {
		if _, _, ok := vanillaIcon("java/" + n); !ok {
			t.Errorf("no icon for java item %s", n)
		}
	}
}
