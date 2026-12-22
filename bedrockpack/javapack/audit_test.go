package javapack

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"strings"
	"testing"
)

func solidPNG(w, h int, c color.NRGBA) []byte {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		m.SetNRGBA(i%w, i/w, c)
	}
	var b bytes.Buffer
	_ = png.Encode(&b, m)
	return b.Bytes()
}

func auditConvert(t *testing.T, in *Input) map[string][]byte {
	t.Helper()
	res, err := Convert(in)
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(res.Zip), int64(len(res.Zip)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, f := range z.File {
		r, _ := f.Open()
		out[f.Name], _ = io.ReadAll(r)
	}
	return out
}

func TestCommaBeforeComment(t *testing.T) {
	for _, s := range []string{"{\"a\":1, // c\n}", "[1, /* c */ ]", `{"a":[1,2,],}`, `{"a":",}"}`} {
		var v any
		if err := json.Unmarshal(stripJSON([]byte(s)), &v); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
}

func TestGeometryParents(t *testing.T) {
	for range 50 {
		g := map[string]*geometry{}
		parseGeometries([]byte(`{"geometry.a:geometry.b":{"bones":[{"name":"a"}]},"geometry.b:geometry.c":{"bones":[{"name":"b"}]}}`), g)
		parseGeometries([]byte(`{"geometry.c":{"texturewidth":32,"bones":[{"name":"c"}]},"geometry.x:geometry.y":{},"geometry.y:geometry.x":{}}`), g)
		resolveParents(g)
		if n := len(g["geometry.a"].bones); n != 3 || g["geometry.a"].texW != 32 {
			t.Fatalf("%d bones, width %v", n, g["geometry.a"].texW)
		}
	}
}

func TestBadGeometryCostsItself(t *testing.T) {
	g := map[string]*geometry{}
	parseGeometries([]byte(`{"minecraft:geometry":[{"description":{"identifier":"geometry.odd","texture_width":"64"}},{"description":{"identifier":"geometry.ok"}}]}`), g)
	if g["geometry.ok"] == nil {
		t.Fatal("the good geometry is gone")
	}
}

func TestTopPackGlyphs(t *testing.T) {
	red, blue := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 0, 255, 255}
	low := &Source{files: map[string][]byte{"font/glyph_e1.png": solidPNG(256, 256, red)}}
	top := &Source{files: map[string][]byte{"font/glyph_e1.png": solidPNG(256, 256, blue)}}
	for n, d := range auditConvert(t, &Input{Packs: []*Source{low, top}}) {
		if strings.HasSuffix(n, "glyph_e1.png") {
			img, _ := png.Decode(bytes.NewReader(d))
			if c := color.NRGBAModel.Convert(img.At(3, 3)); c != blue {
				t.Fatalf("glyph colour %v", c)
			}
			return
		}
	}
	t.Fatal("no glyph sheet")
}

func TestFlipbook(t *testing.T) {
	strip := solidPNG(16, 64, color.NRGBA{9, 9, 9, 255})
	files := auditConvert(t, &Input{
		Items: []Item{{ID: "m:x", Data: map[string]any{"components": map[string]any{"minecraft:icon": "x"}}}},
		Packs: []*Source{{files: map[string][]byte{
			"textures/item_texture.json":      []byte(`{"texture_data":{"x":{"textures":"textures/items/x"}}}`),
			"textures/items/x.png":            strip,
			"textures/blocks/lava_still.png":  strip,
			"textures/flipbook_textures.json": []byte(`[{"flipbook_texture":"textures/items/x","atlas_tile":"x","ticks_per_frame":4,"frames":[0,2,9],"blend_frames":false}]`),
		}}}})
	if got := string(files["assets/delta/textures/item/items/x.png.mcmeta"]); got != `{"animation":{"frames":[0,2],"frametime":4}}` {
		t.Errorf("item: %q", got)
	}
	if files["assets/minecraft/textures/block/lava_still.png.mcmeta"] == nil {
		t.Error("lava: no animation")
	}
}

func TestFaceUV(t *testing.T) {
	c := geoCube{Size: [3]float64{8.5, 6, 4}, UV: json.RawMessage(`{"north":{"uv":[1,2]},"east":{"uv":[0,0]},"up":{"uv":[0,0],"uv_rotation":90}}`)}
	f := cubeFaces(c, false)
	if f[0].uv != [4]float64{1, 2, 9.5, 8} || f[1].uv != [4]float64{0, 0, 4, 6} || f[4].uv != [4]float64{8.5, 4, 0, 0} || f[4].turn != 90 {
		t.Errorf("per face: %+v", f)
	}
	c.UV = json.RawMessage(`[0,0]`)
	if f = cubeFaces(c, false); f[0].uv != [4]float64{4, 4, 12, 10} {
		t.Errorf("box: %+v", f[0])
	}
	if f = cubeFaces(geoCube{Size: [3]float64{0.5, 6, 4}, UV: c.UV}, false); !f[0].ok {
		t.Error("a thin cube lost its front")
	}
}

func TestSoundDefinitions(t *testing.T) {
	read := func(n string) ([]byte, bool) { return []byte("o"), n == "sounds/mob.cow.ogg" }
	out := SoundFiles([]byte(`{"a":{"sounds":[{"name":"sounds/mob.cow","volume":0}]},"b":{"sounds":3},"c":{"max_distance":"9","sounds":["sounds/mob.cow.ogg"]}}`), read)
	if got := string(out["assets/minecraft/sounds.json"]); got != `{"a":{"sounds":[{"name":"delta:mob.cow","volume":0.0001}]},"c":{"sounds":[{"name":"delta:mob.cow"}]}}` {
		t.Error(got)
	}
}

func TestTGAKinds(t *testing.T) {
	head := func(kind, bpp byte) []byte {
		h := make([]byte, 18)
		h[2], h[12], h[14], h[16] = kind, 1, 1, bpp
		return h
	}
	pal := head(1, 8)
	pal[1], pal[5], pal[7] = 1, 2, 24
	red := color.NRGBA{255, 0, 0, 255}
	for name, b := range map[string][]byte{
		"palette":  append(pal, 1, 2, 3, 0, 0, 255, 1),
		"16 bit":   append(head(2, 16), 0x00, 0x7c),
		"no alpha": append(head(2, 32), 0, 0, 255, 0),
	} {
		img, err := decodeTGA(b)
		if err != nil || img.At(0, 0) != color.Color(red) {
			t.Errorf("%s: %v %v", name, img, err)
		}
	}
}

func TestOddFolderName(t *testing.T) {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, n := range []string{"ȺȺȺȺ/manifest.json", "ȺȺȺȺ/Texts/A.lang"} {
		f, _ := w.Create(n)
		_, _ = f.Write([]byte("{}"))
	}
	_ = w.Close()
	s, err := ReadSource(bytes.NewReader(b.Bytes()), int64(b.Len()), "", "", "")
	if err != nil || s.OwnName("texts/a.lang") != "Texts/A.lang" {
		t.Fatal(err, s)
	}
}

func TestTinyTextureClaim(t *testing.T) {
	b := &builder{in: &Input{Packs: []*Source{{files: map[string][]byte{"t.png": solidPNG(2048, 16, color.NRGBA{1, 2, 3, 255})}}}},
		geos: map[string]*geometry{"geometry.g": {texW: 0.001, texH: 1, bones: []geoBone{{Name: "head", Cubes: []geoCube{
			{Origin: [3]float64{-4, 24, -4}, Size: [3]float64{8, 8, 8}, UV: json.RawMessage(`[0,0]`)}}}}}}}
	data, ok := b.synthLayer(&attachable{geometry: map[string]string{"default": "geometry.g"}, textures: map[string]string{"default": "t"}}, "head")
	if cfg, err := png.DecodeConfig(bytes.NewReader(data)); !ok || err != nil || cfg.Width != 2048 {
		t.Fatal(ok, err, cfg)
	}
}
