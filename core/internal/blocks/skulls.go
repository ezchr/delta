package blocks

import (
	"strconv"
	"strings"

	"delta/core/internal/javamap"
)

// Geyser's player heads with a skin, which other servers use too: one custom block and item per skin,
// named after the skin's texture on Mojang's server. Their 21 states count a + 7b: 0 in the hand, 1-4 on a
// wall (north, east, south, west), 5-20 on the floor by Java rotation.

const skullPrefix = "geyser_custom:player_skull_"

// SkullSkin is the texture hash of a skinned head's block or item name ("" for any other name).
func SkullSkin(name string) string {
	hash, ok := strings.CutPrefix(name, skullPrefix)
	if !ok || len(hash) < 32 || len(hash) > 64 || strings.Trim(hash, "0123456789abcdef") != "" {
		return ""
	}
	return hash
}

// skullState is the Java state of a skinned head.
func skullState(props map[string]any) uint32 {
	n := 0
	for name, scale := range map[string]int{"geyser_skull:bits_a": 1, "geyser_skull:bits_b": 7} {
		switch v := props[name].(type) {
		case int32:
			n += int(v) * scale
		case int64:
			n += int(v) * scale
		case int:
			n += v * scale
		}
	}
	name, prop, value := "minecraft:player_head", "rotation", strconv.Itoa(max(0, n-5)&15)
	if n >= 1 && n <= 4 {
		name, prop, value = "minecraft:player_wall_head", "facing", [...]string{"north", "east", "south", "west"}[n-1]
	}
	def, _ := javamap.NameDefault("minecraft:player_head")
	state, _ := JavaSwap(uint32(def), name)
	if b := JavaBlockOf(state); b != nil {
		if s, ok := b.With(state, prop, value); ok {
			state = s
		}
	}
	return state
}
