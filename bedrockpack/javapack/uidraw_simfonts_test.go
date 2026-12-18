package javapack

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/draw"
	"image/png"
	"io"
	"strings"
	"testing"
)

// addJavaTextures adds a Java client's item, block and GUI pictures (from its jar, given by the
// one running the preview) so the preview draws the icon fonts that point at them.
func addJavaTextures(t *testing.T, files map[string][]byte, jar string) {
	if jar == "" {
		return
	}
	zr, err := zip.OpenReader(jar)
	if err != nil {
		t.Logf("java jar: %v", err)
		return
	}
	defer zr.Close()
	for _, f := range zr.File {
		n := f.Name
		if _, have := files[n]; have || !strings.HasSuffix(n, ".png") || !(strings.HasPrefix(n, "assets/minecraft/textures/item/") ||
			strings.HasPrefix(n, "assets/minecraft/textures/block/") || strings.HasPrefix(n, "assets/minecraft/textures/gui/")) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		files[n] = b
	}
}

// addPackFonts adds every other font of the converted pack (the icon fonts) to the preview.
func (fs *fontSim) addPackFonts(files map[string][]byte) {
	imgs := map[string]*image.NRGBA{}
	load := func(rl string) *image.NRGBA {
		ns, p, ok := strings.Cut(rl, ":")
		if !ok {
			ns, p = "minecraft", rl
		}
		key := "assets/" + ns + "/textures/" + p
		if im, ok := imgs[key]; ok {
			return im
		}
		b, ok := files[key]
		if !ok {
			return nil
		}
		src, err := png.Decode(bytes.NewReader(b))
		if err != nil {
			return nil
		}
		n := image.NewNRGBA(src.Bounds())
		draw.Draw(n, n.Bounds(), src, src.Bounds().Min, draw.Src)
		imgs[key] = n
		return n
	}
	for name, raw := range files {
		if !strings.HasPrefix(name, "assets/") || !strings.Contains(name, "/font/") || !strings.HasSuffix(name, ".json") {
			continue
		}
		ns, file, _ := strings.Cut(strings.TrimPrefix(name, "assets/"), "/font/")
		id := ns + ":" + strings.TrimSuffix(file, ".json")
		if _, ok := fs.fonts[id]; ok {
			continue
		}
		var def struct {
			Providers []struct {
				Type, File     string
				Height, Ascent int
				Chars          []string
				Advances       map[string]float64
			}
		}
		if json.Unmarshal(raw, &def) != nil {
			continue
		}
		m := map[rune]simGlyph{}
		for _, p := range def.Providers {
			if p.Type == "space" {
				for k, v := range p.Advances {
					m[[]rune(k)[0]] = simGlyph{space: true, advance: int(v)}
				}
				continue
			}
			im := load(p.File)
			if im == nil || len(p.Chars) == 0 {
				continue
			}
			rows, cols := len(p.Chars), len([]rune(p.Chars[0]))
			cw, ch := im.Bounds().Dx()/cols, im.Bounds().Dy()/rows
			h := p.Height
			if h == 0 {
				h = 8
			}
			scale := float64(h) / float64(ch)
			for ry, row := range p.Chars {
				for cx, r := range []rune(row) {
					if _, ok := m[r]; ok || r == 0 {
						continue
					}
					g := simGlyph{img: im, x: cx * cw, y: ry * ch, cw: cw, ch: ch, scale: scale, ascent: p.Ascent}
					w := opaqueWidth(im.SubImage(image.Rect(g.x, g.y, g.x+cw, g.y+ch)).(*image.NRGBA))
					g.advance = int(0.5+float64(w)*scale) + 1
					m[r] = g
				}
			}
		}
		fs.fonts[id] = m
	}
}
