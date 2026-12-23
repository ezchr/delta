package javapack

import "testing"

// A picture of the client's items is drawn centred in its box, whatever its place and size: the
// glyph's top (its line's top + 11 - its height) and middle land within a pixel of the box's.
func TestIconCentring(t *testing.T) {
	boxes := map[int]bool{}
	for b := 10; b <= 40; b++ {
		boxes[b] = true
	}
	a := &DrawAtlas{icons: true, variants: usedIconVariants(boxes)}
	worst := 0.0
	for size := 10; size <= 40; size++ {
		for y := 0; y < 3*uiRow; y++ {
			im := DrawImage{Tex: "textures/items/apple", X: 100, Y: 40 + y, W: size, H: size}
			e := a.iconEmit(im, 0)
			if e == nil {
				t.Fatal("no icon for apple")
			}
			top := e.line*uiRow + e.dy
			dy := float64(2*top+e.h-(2*im.Y+im.H)) / 2
			dx := float64(2*e.x+e.h-(2*im.X+im.W)) / 2
			if d := max(abs64(dx), abs64(dy)); d > worst {
				worst = d
			}
			if abs64(dy) > 2.5 || abs64(dx) > 1 {
				t.Errorf("box %dx%d at y %d: glyph %d high, off by %.1f, %.1f", size, size, im.Y, e.h, dx, dy)
			}
		}
	}
	t.Logf("worst offset %.1f px", worst)
}

func abs64(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

// Before any conversion made an icon at its box's size, the plain glyphs of the client's and the packs' own
// icons are within two pixels of the middle, in a box of any size.
func TestPlainIconCentring(t *testing.T) {
	a := &DrawAtlas{icons: true, have: map[int]map[iconVariant]bool{}, formIcons: map[string]rune{"textures/ui/own": 0xE000}}
	for size := 12; size <= 48; size++ {
		for y := 40; y < 40+2*uiRow; y++ {
			im := DrawImage{X: 100, Y: y, W: size, H: size}
			im.Tex = "textures/items/apple"
			game := a.iconEmit(im, 0)
			im.Tex = "textures/ui/own"
			for _, e := range []*uiEmit{game, a.packIconEmit(im, 0)} {
				if off := abs64(float64(2*(e.line*uiRow+e.dy)+e.h-(2*y+size)) / 2); e.h != iconCell || off > 2 {
					t.Errorf("box %d at y %d: %s %d high, off by %.1f", size, y, e.font, e.h, off)
				}
			}
		}
	}
}
