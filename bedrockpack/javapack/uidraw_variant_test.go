package javapack

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/ezchr/delta/bedrockpack/jsonui"
)

func testPNG(t *testing.T, w, h int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{uint8(x * 10), 200, 0, 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestPictureVariants(t *testing.T) {
	lib := &uiLib{textures: map[string]*uiTexture{"t": {data: testPNG(t, 10, 4), rank: 2}}}
	v := lib.makeVariant("t#c2,0,6,4#g#a50#n1,1,1,1")
	if v == nil {
		t.Fatal("no variant")
	}
	img := v.decode()
	if img.Bounds().Dx() != 4 || img.Bounds().Dy() != 4 {
		t.Fatalf("crop %v", img.Bounds())
	}
	p := img.NRGBAAt(0, 0)
	if p.R != p.G || p.G != p.B || p.A != 128 {
		t.Fatalf("gray/alpha %v", p)
	}
	if !v.isNine || v.nine != [4]int{1, 1, 1, 1} {
		t.Fatal("nine")
	}
	if lib.makeVariant("t#c0,0,20,4") != nil || lib.makeVariant("t#x") != nil {
		t.Fatal("bad steps must give nothing")
	}
}

func TestSpriteVariantClipAndUV(t *testing.T) {
	lib := &uiLib{textures: map[string]*uiTexture{"t": {data: testPNG(t, 10, 10), rank: 2}}}
	b := &uiBuild{lib: lib, scale: 1}
	mk := func(props map[string]any) *uiInst {
		c := &jsonui.Control{Props: props, Bag: map[string]any{}, Alpha: 1, Visible: true}
		return &uiInst{ctl: c, d: props}
	}
	// left keeps the left part: ratio 0.3 cuts 30% off the right
	tex, x, _, w, _, ok := b.spriteVariant(mk(map[string]any{"clip_direction": "left", "clip_ratio": 0.3}), "t", 0, 0, 100, 10)
	if !ok || tex != "t#c0,0,7,10" || x != 0 || w != 70 {
		t.Fatalf("left: %s %v %v", tex, x, w)
	}
	tex, x, _, w, _, _ = b.spriteVariant(mk(map[string]any{"clip_direction": "right", "clip_ratio": 0.3}), "t", 0, 0, 100, 10)
	if tex != "t#c3,0,10,10" || x != 30 || w != 70 {
		t.Fatalf("right: %s %v %v", tex, x, w)
	}
	tex, _, _, _, _, _ = b.spriteVariant(mk(map[string]any{"uv": []any{2.0, 2.0}, "uv_size": []any{4.0, 4.0}}), "t", 0, 0, 10, 10)
	if tex != "t#c2,2,6,6" {
		t.Fatalf("uv: %s", tex)
	}
	// fill: a 10x10 picture in a 20x10 rect keeps its middle half rows
	tex, _, _, _, _, _ = b.spriteVariant(mk(map[string]any{"fill": true}), "t", 0, 0, 20, 10)
	if tex != "t#c0,3,10,8" {
		t.Fatalf("fill: %s", tex)
	}
	tex, _, _, _, _, _ = b.spriteVariant(mk(map[string]any{"grayscale": true, "nineslice_size": 2.0}), "t", 0, 0, 10, 10)
	if tex != "t#n2,2,2,2#g" {
		t.Fatalf("nine/gray: %s", tex)
	}
	n := mk(map[string]any{})
	n.ctl.Alpha = 0.5
	if tex, _, _, _, _, _ = b.spriteVariant(n, "t", 0, 0, 10, 10); tex != "t#a50" {
		t.Fatalf("alpha: %s", tex)
	}
	// a static clips_children parent cuts the picture
	p := &jsonui.Control{Props: map[string]any{"clips_children": true}, Visible: true, Alpha: 1, Rect: [4]float64{0, 0, 5, 10}}
	n = mk(map[string]any{})
	n.ctl.Parent = p
	tex, _, _, w, _, _ = b.spriteVariant(n, "t", 0, 0, 10, 10)
	if tex != "t#c0,0,5,10" || w != 5 {
		t.Fatalf("clips_children: %s %v", tex, w)
	}
}
