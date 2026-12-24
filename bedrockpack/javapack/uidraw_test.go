package javapack

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestDrawScreensPreview converts a real pack with drawn screens and draws sample forms the way
// the Java client draws the dialog's body (fonts, ascents, advances, tints), into PNG files.
//
//	DELTA_UI_PACK    an unpacked Bedrock pack with form screens
//	DELTA_UI_SAMPLES a folder of <screen>/sample.json ({"title", "body", "buttons": [{"text", "image"}]};
//	                 a custom form: "elements" (FormElementIn's fields) and "open")
//	DELTA_UI_ASCII   the client's assets/minecraft/textures/font folder (ascii.png, nonlatin_european.png)
//	DELTA_UI_OUT     where to write <screen>.png
//	DELTA_UI_SMALL   set: the small layout (screens wider than SmallWidth scaled down)
func TestDrawScreensPreview(t *testing.T) {
	packDir, samples, fontDir, out := os.Getenv("DELTA_UI_PACK"), os.Getenv("DELTA_UI_SAMPLES"), os.Getenv("DELTA_UI_ASCII"), os.Getenv("DELTA_UI_OUT")
	if packDir == "" || samples == "" || out == "" {
		t.Skip("DELTA_UI_PACK, DELTA_UI_SAMPLES and DELTA_UI_OUT not set")
	}
	src, err := ReadDir(packDir)
	if err != nil {
		t.Fatal(err)
	}
	var game *Source
	if g := os.Getenv("DELTA_UI_GAME"); g != "" {
		game, _ = ReadDir(g)
	}
	in := &Input{Packs: []*Source{src}, DrawScreens: true, FormIcons: true, GameUI: game, MenuSize: os.Getenv("DELTA_UI_MENU"), FineOffsets: os.Getenv("DELTA_UI_COARSE") == ""}
	res, err := Convert(in)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("DELTA_UI_SECOND") != "" && res.Draw != nil {
		// As a server's second conversion: with the pictures and icon sizes the samples' forms
		// asked for (DrawAtlas.PicWants, Wants).
		dirs, _ := os.ReadDir(samples)
		for _, d := range dirs {
			raw, err := os.ReadFile(filepath.Join(samples, d.Name(), "sample.json"))
			if err != nil {
				continue
			}
			var s struct {
				Title, Body string
				Buttons     []struct{ Text, Image string }
				Elements    []FormElementIn
			}
			if json.Unmarshal(raw, &s) != nil {
				continue
			}
			for _, small := range []bool{false, true} {
				if m := in.MenuSize; m != "" && small != (m == MenuSmall) {
					continue
				}
				dd := &DrawData{Title: s.Title, Body: s.Body, Small: small, Custom: s.Elements}
				for _, b := range s.Buttons {
					dd.Buttons = append(dd.Buttons, FormButtonIn{Text: b.Text, Image: b.Image})
				}
				if dl, ok := res.Draw.LayoutForm(dd); ok {
					res.Draw.Compile(dl)
				}
			}
		}
		in.PicWants, in.IconWants = res.Draw.PicWants(), res.Draw.Wants()
		t.Logf("second conversion: %d pictures, %d icon sizes asked for", len(in.PicWants), len(in.IconWants))
		if res, err = Convert(in); err != nil {
			t.Fatal(err)
		}
	}
	if res.Draw == nil {
		t.Fatal("no drawn screens")
	}
	t.Logf("atlas: %d sheets, %d glyphs, %d bytes; pack %d bytes", res.Draw.Sheets, res.Draw.Glyphs, res.Draw.Bytes, len(res.Zip))
	if z := os.Getenv("DELTA_UI_ZIP"); z != "" {
		os.WriteFile(z, res.Zip, 0o644)
	}
	files := unzipAll(t, res.Zip)
	if fontDir != "" {
		for _, n := range []string{"ascii.png", "nonlatin_european.png"} {
			if b, err := os.ReadFile(filepath.Join(fontDir, n)); err == nil {
				files["assets/minecraft/textures/font/"+n] = b
			}
		}
	}
	addJavaTextures(t, files, os.Getenv("DELTA_UI_JAVA"))
	r := newFontSim(t, files)
	r.addPackFonts(files)
	os.MkdirAll(out, 0o755)
	dirs, _ := os.ReadDir(samples)
	for _, d := range dirs {
		raw, err := os.ReadFile(filepath.Join(samples, d.Name(), "sample.json"))
		if err != nil {
			continue
		}
		var s struct {
			Title, Body string
			Buttons     []struct{ Text, Image string }
			Elements    []FormElementIn
			Open        int
			Scroll      int // scroll every scrolling panel down this far
		}
		if json.Unmarshal(raw, &s) != nil {
			continue
		}
		// Screens behind a lazy router (jsonui-kit) need its marker as well.
		if os.Getenv("DELTA_UI_LAZY") != "" && !strings.Contains(s.Title, "§j§l:") {
			s.Title = "§j§l:" + d.Name() + ";1" + s.Title
		}
		dd := &DrawData{Title: s.Title, Body: s.Body, Small: os.Getenv("DELTA_UI_SMALL") != "", Custom: s.Elements, Open: s.Open}
		for _, b := range s.Buttons {
			dd.Buttons = append(dd.Buttons, FormButtonIn{Text: b.Text, Image: b.Image})
		}
		dl, ok := res.Draw.LayoutForm(dd)
		if ok && s.Scroll > 0 {
			dd.Scroll = map[string]int{}
			open := dd.Open
			dd.Open = 0 // the panels' scroll areas, before an open list takes the clicks
			dl, _ = res.Draw.LayoutForm(dd)
			dd.Open = open
			for _, h := range dl.Hits {
				if h.Button == HitScroll {
					dd.Scroll[h.Key] = s.Scroll
				}
			}
			dl, ok = res.Draw.LayoutForm(dd)
		}
		if !ok {
			var miss []string
			if dl != nil {
				miss = dl.Missing
			}
			t.Logf("%s: not drawn %v", d.Name(), miss)
			continue
		}
		if os.Getenv("DELTA_UI_DUMP") != "" {
			for _, im := range dl.Images {
				t.Logf("  image %s %d,%d %dx%d", im.Tex, im.X, im.Y, im.W, im.H)
			}
			for _, h := range dl.Hits {
				t.Logf("  hit %+v", h)
			}
		}
		c := res.Draw.Compile(dl)
		for _, m := range c.Missing { // a picture the packs or the game have came out blank
			if res.Draw.uiLib().textures[m] != nil {
				t.Errorf("%s: %s is blank", d.Name(), m)
			}
		}
		img := r.render(c)
		f, _ := os.Create(filepath.Join(out, d.Name()+".png"))
		png.Encode(f, img)
		f.Close()
		runs := 0
		for _, l := range c.Lines {
			runs += len(l)
		}
		t.Logf("%s: %dx%d, %d images, %d texts, %d hits, %d lines, %d runs, missing %v %v", d.Name(), dl.W, dl.H,
			len(dl.Images), len(dl.Texts), len(dl.Hits), len(c.Lines), runs, dl.Missing, c.Missing)
	}
}

func unzipAll(t *testing.T, z []byte) map[string][]byte {
	zr, err := zip.NewReader(bytes.NewReader(z), int64(len(z)))
	if err != nil {
		t.Fatal(err)
	}
	m := map[string][]byte{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		m[f.Name] = b
	}
	return m
}

type simGlyph struct {
	img          *image.NRGBA
	x, y, cw, ch int
	scale        float64
	ascent       int
	advance      int
	space        bool
}

type fontSim struct {
	fonts map[string]map[rune]simGlyph
}

func newFontSim(t *testing.T, files map[string][]byte) *fontSim {
	fs := &fontSim{fonts: map[string]map[rune]simGlyph{}}
	imgs := map[string]*image.NRGBA{}
	load := func(rl string) *image.NRGBA {
		ns, p, _ := strings.Cut(rl, ":")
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
	n := 3*uiMaxDY + 2 + sideMaxDY + 1
	pictures := 0 // the sidebar's picture fonts
	for files["assets/"+Namespace+"/font/sbp"+itoa(pictures)+".json"] != nil {
		pictures++
	}
	for i := 0; i < n+pictures; i++ {
		dy, name, file := i, UIFont(i), "ui"
		if i > n {
			dy = i - n - 1
			name, file = Namespace+":sbp"+itoa(dy), "sbp"
		} else if i > 3*uiMaxDY+2 {
			dy = i - 3*uiMaxDY - 3
			name, file = SideFont(dy), "sb"
		} else if i > 2*uiMaxDY+1 {
			dy = i - 2*uiMaxDY - 2
			name, file = LargeFont(dy), "ul"
		} else if i > uiMaxDY {
			dy = i - uiMaxDY - 1
			name, file = SmallFont(dy), "us"
		}
		var def struct {
			Providers []struct {
				Type     string
				File     string
				Height   int
				Ascent   int
				Chars    []string
				Advances map[string]float64
			}
		}
		json.Unmarshal(files["assets/"+Namespace+"/font/"+file+itoa(dy)+".json"], &def)
		m := map[rune]simGlyph{}
		for _, p := range def.Providers {
			if p.Type == "space" {
				for k, v := range p.Advances {
					m[[]rune(k)[0]] = simGlyph{space: true, advance: int(v)}
				}
				continue
			}
			im := load(p.File)
			if im == nil {
				continue
			}
			rows := len(p.Chars)
			cols := len([]rune(p.Chars[0]))
			cw, ch := im.Bounds().Dx()/cols, im.Bounds().Dy()/rows
			h := p.Height
			if h == 0 {
				h = 8
			}
			scale := float64(h) / float64(ch)
			for ry, row := range p.Chars {
				for cx, r := range []rune(row) {
					if r == 0 {
						continue
					}
					if _, ok := m[r]; ok {
						continue
					}
					g := simGlyph{img: im, x: cx * cw, y: ry * ch, cw: cw, ch: ch, scale: scale, ascent: p.Ascent}
					w := opaqueWidth(im.SubImage(image.Rect(g.x, g.y, g.x+cw, g.y+ch)).(*image.NRGBA))
					g.advance = int(0.5+float64(w)*scale) + 1
					m[r] = g
				}
			}
		}
		fs.fonts[name] = m
	}
	return fs
}

func itoa(i int) string { return strconv.Itoa(i) }

// render draws the compiled lines as the client would, with the dialog's dark background.
func (fs *fontSim) render(c *Compiled) *image.NRGBA {
	z := 1 // DELTA_UI_ZOOM: screen pixels to a GUI pixel
	if v, err := strconv.Atoi(os.Getenv("DELTA_UI_ZOOM")); err == nil {
		z = v
	}
	h := len(c.Lines)*uiRow + 20
	img := image.NewNRGBA(image.Rect(0, 0, (c.Width+20)*z, h*z))
	draw.Draw(img, img.Bounds(), &image.Uniform{color.NRGBA{16, 16, 16, 255}}, image.Point{}, draw.Src)
	for li, line := range c.Lines {
		x := 10
		top := 10 + li*uiRow
		for _, run := range line {
			m := fs.fonts[run.Font]
			for _, r := range run.Text {
				g, ok := m[r]
				if !ok {
					x += 6
					continue
				}
				if g.space {
					x += g.advance
					continue
				}
				dw, dh := int(float64(g.cw)*g.scale+0.5), int(float64(g.ch)*g.scale+0.5)
				y := top + 7 - g.ascent
				tint := image.NewNRGBA(image.Rect(0, 0, g.cw, g.ch))
				for yy := 0; yy < g.ch; yy++ {
					for xx := 0; xx < g.cw; xx++ {
						p := g.img.NRGBAAt(g.x+xx, g.y+yy)
						p.R = uint8(uint32(p.R) * (run.Color >> 16 & 255) / 255)
						p.G = uint8(uint32(p.G) * (run.Color >> 8 & 255) / 255)
						p.B = uint8(uint32(p.B) * (run.Color & 255) / 255)
						tint.SetNRGBA(xx, yy, p)
					}
				}
				scaleOver(img, image.Rect(x*z, y*z, (x+dw)*z, (y+dh)*z), tint)
				if run.Bold {
					scaleOver(img, image.Rect((x+1)*z, y*z, (x+1+dw)*z, (y+dh)*z), tint)
				}
				x += g.advance
				if run.Bold {
					x++
				}
			}
		}
	}
	// click areas, as thin outlines
	for _, hit := range c.Hits {
		if z > 1 {
			break
		}
		for xx := hit.X; xx < hit.X+hit.W; xx++ {
			img.Set(10+xx, 10+hit.Y+hit.H-1, color.NRGBA{255, 0, 255, 120})
		}
	}
	return img
}

func scaleOver(dst *image.NRGBA, r image.Rectangle, src *image.NRGBA) {
	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			p := src.NRGBAAt((x-r.Min.X)*sw/r.Dx(), (y-r.Min.Y)*sh/r.Dy())
			if p.A == 0 || !(image.Point{x, y}.In(dst.Bounds())) {
				continue
			}
			q := dst.NRGBAAt(x, y)
			a := uint32(p.A)
			mix := func(s, d uint8) uint8 { return uint8((uint32(s)*a + uint32(d)*(255-a)) / 255) }
			dst.SetNRGBA(x, y, color.NRGBA{mix(p.R, q.R), mix(p.G, q.G), mix(p.B, q.B), 255})
		}
	}
}
