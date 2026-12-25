package javapack

import (
	"image"
	"image/color"
	"testing"
)

func TestTenLines(t *testing.T) {
	if got := tenLines([]string{"§cAbc§fDe"}, 200, textNormal)[0]; got != "§l§c§lABC§f§lDE" {
		t.Errorf("wide: %q", got)
	}
	if got := tenLines([]string{"§cAbcdefgh"}, 30, textNormal)[0]; got != "§cABCDEFGH" {
		t.Errorf("narrow: %q", got)
	}
}

func TestNineResize(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 8, 4))
	for x := range 8 {
		for y := range 4 {
			img.SetNRGBA(x, y, color.NRGBA{9, 9, 9, 255})
		}
	}
	nine := [4]int{2, 1, 2, 1}
	if nineVaried(img, nine) {
		t.Error("a plain middle is not varied")
	}
	img.SetNRGBA(4, 2, color.NRGBA{200, 0, 0, 255})
	if !nineVaried(img, nine) {
		t.Error("a drawing in the middle is varied")
	}
	img.SetNRGBA(7, 3, color.NRGBA{0, 200, 0, 255})
	out := nineResize(img, nine, 20, 10)
	if out == nil || out.NRGBAAt(19, 9).G != 200 || out.NRGBAAt(18, 9).G == 200 {
		t.Error("corners keep their size")
	}
	if nineResize(img, nine, 4, 10) != nil {
		t.Error("borders that do not fit")
	}
}

// TestHudNineSmall: a HUD nine-slice drawn smaller than its borders is the whole picture stretched.
func TestHudNineSmall(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for i := range src.Pix {
		src.Pix[i] = 255
	}
	b := &builder{in: &Input{}, files: map[string][]byte{}, usedSafe: map[string]bool{}}
	b.uiLib = &uiLib{textures: map[string]*uiTexture{"textures/ui/box": {isNine: true, nine: [4]int{3, 3, 3, 3}}}}
	ui := &hudUI{b: b, ov: &HudOverlay{}}
	for _, size := range []float64{4, 20} {
		if !ui.tiles("box", "textures/ui/box", map[string]any{}, src, lin{}, lin{}, lin{0, size}, lin{0, size}, 0) {
			t.Errorf("not drawn at %v", size)
		}
	}
}
