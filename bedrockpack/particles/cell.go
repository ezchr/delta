package particles

import (
	"fmt"
	"strings"
)

// Cell is the key of a picture in a particle texture: u and v are where it starts, 0 to 1.
func Cell(texture string, u, v float64) string {
	t := strings.TrimSuffix(strings.ToLower(texture), ".png")
	return fmt.Sprintf("%s@%.4f,%.4f", t, u, v)
}

// NeedsData reports whether a Java particle type takes a block, an item, a colour or another option
// that its name does not give.
func NeedsData(java string) bool {
	switch java {
	case "block", "block_marker", "block_crumble", "falling_dust", "dust_pillar", "item", "dust", "dust_color_transition",
		"entity_effect", "effect", "instant_effect", "tinted_leaves", "flash", "vibration", "trail", "sculk_charge", "shriek",
		"dragon_breath", "geyser", "geyser_base", "geyser_poof", "geyser_plume":
		return true
	}
	return false
}
