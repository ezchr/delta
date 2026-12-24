package javapack

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// drawSide draws a sidebar as the Java client does, on a screen of gw x gh GUI pixels at GUI
// scale s (Gui.displayScoreboardSidebar: widths, places and background), and gives the
// background's width.
func (fs *fontSim) drawSide(v *SideView, gw, gh, s int, bg color.NRGBA) (*image.NRGBA, int) {
	img := image.NewNRGBA(image.Rect(0, 0, gw*s, gh*s))
	draw.Draw(img, img.Bounds(), &image.Uniform{bg}, image.Point{}, draw.Src)
	width := func(l []DrawRun) int {
		w := 0
		for _, r := range l {
			for _, c := range r.Text {
				w += fs.fonts[r.Font][c].advance
				if r.Bold {
					w++
				}
			}
		}
		return w
	}
	title := width(v.Title)
	most := title
	for _, l := range v.Lines {
		most = max(most, width(l))
	}
	n := len(v.Lines)
	bottom := gh/2 + n*9/3
	x0, x1 := gw-most-3, gw-1
	top := bottom - n*9
	back := func(y0, y1 int, a uint8) {
		tint := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		tint.SetNRGBA(0, 0, color.NRGBA{0, 0, 0, a})
		if x1 > x0-2 {
			scaleOver(img, image.Rect((x0-2)*s, y0*s, x1*s, y1*s), tint)
		}
	}
	back(top-10, top-1, 102)
	back(top-1, bottom, 77)
	line := func(l []DrawRun, x, y int) {
		for _, run := range l {
			m := fs.fonts[run.Font]
			for _, r := range run.Text {
				g := m[r]
				if !g.space && g.img != nil {
					glyph := func(dx, dy int, col uint32) {
						tint := image.NewNRGBA(image.Rect(0, 0, g.cw, g.ch))
						for yy := 0; yy < g.ch; yy++ {
							for xx := 0; xx < g.cw; xx++ {
								p := g.img.NRGBAAt(g.x+xx, g.y+yy)
								p.R = uint8(uint32(p.R) * (col >> 16 & 255) / 255)
								p.G = uint8(uint32(p.G) * (col >> 8 & 255) / 255)
								p.B = uint8(uint32(p.B) * (col & 255) / 255)
								tint.SetNRGBA(xx, yy, p)
							}
						}
						w, h := int(float64(g.cw)*g.scale*float64(s)+0.5), int(float64(g.ch)*g.scale*float64(s)+0.5)
						px, py := (x+dx)*s, (y+7-g.ascent+dy)*s
						scaleOver(img, image.Rect(px, py, px+w, py+h), tint)
					}
					if run.Shadow {
						glyph(1, 1, run.Color>>2&0x3F3F3F)
						if run.Bold {
							glyph(2, 1, run.Color>>2&0x3F3F3F)
						}
					}
					glyph(0, 0, run.Color)
					if run.Bold {
						glyph(1, 0, run.Color)
					}
				}
				x += g.advance
				if run.Bold {
					x++
				}
			}
		}
	}
	line(v.Title, x0+most/2-title/2, top-9)
	for i, l := range v.Lines {
		line(l, x0, bottom-(n-i)*9)
	}
	return img, max(0, x1-(x0-2))
}

func writePNG(t *testing.T, path string, img image.Image) {
	os.MkdirAll(filepath.Dir(path), 0o755)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

// testSidePack is a pack with a sidebar of its own (a nine-sliced window, a title band, icons of
// a fixed size, a marker in the title) that hides the game's for its marker, and one control of
// the game's changed for every other title; and the game's sidebar in short.
func testSidePack(t *testing.T) (game, pack *Source) {
	dir := t.TempDir()
	write := func(name, s string) {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pic := func(name string, n int, c color.NRGBA) {
		img := image.NewNRGBA(image.Rect(0, 0, n, n))
		for i := range img.Pix {
			img.Pix[i] = 255
		}
		for y := 1; y < n-1; y++ {
			for x := 1; x < n-1; x++ {
				img.SetNRGBA(x, y, c)
			}
		}
		writePNG(t, filepath.Join(dir, name), img)
	}
	black := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	draw.Draw(black, black.Bounds(), &image.Uniform{color.NRGBA{0, 0, 0, 255}}, image.Point{}, draw.Src)
	writePNG(t, filepath.Join(dir, "game/textures/ui/Black.png"), black)
	write("game/ui/scoreboards.json", `{"namespace":"scoreboard",
	 "row":{"type":"label","text":"#player_name_sidebar","size":["default",10],"bindings":[{"binding_name":"#player_name_sidebar","binding_type":"collection","binding_collection_name":"scoreboard_players"}]},
	 "scoreboard_sidebar":{"type":"panel","size":["100%cm","100%c"],"anchor_from":"right_middle","anchor_to":"right_middle","controls":[
	  {"main":{"type":"image","texture":"textures/ui/Black","alpha":"#alpha","size":["100%cm + 4px","100%c"],
	   "bindings":[{"binding_name":"#objective_background_opacity","binding_name_override":"#alpha"}],
	   "controls":[
	    {"title":{"type":"label","size":["default",10],"text":"#objective_sidebar_name","anchor_from":"top_middle","anchor_to":"top_middle","bindings":[{"binding_name":"#objective_sidebar_name"}]}},
	    {"rows":{"type":"stack_panel","size":["100%cm","100%c"],"offset":[0,10],"anchor_from":"top_middle","anchor_to":"top_middle","collection_name":"scoreboard_players",
	     "factory":{"name":"f","control_name":"scoreboard.row"},
	     "bindings":[{"binding_name":"#scoreboard_sidebar_size","binding_name_override":"#collection_length"}]}}]}}]}}`)
	write("game/ui/hud_screen.json", `{"namespace":"hud","root_panel":{"type":"panel","controls":[
	 {"sidebar@scoreboard.scoreboard_sidebar":{"bindings":[{"binding_name":"#scoreboard_sidebar_visible","binding_name_override":"#visible"}]}}]}}`)
	pic("pack/textures/side/window.png", 16, color.NRGBA{60, 30, 20, 255})
	write("pack/textures/side/window.json", `{"nineslice_size":3,"base_size":[16,16]}`)
	pic("pack/textures/side/coin.png", 32, color.NRGBA{250, 200, 40, 255})
	write("pack/ui/hud_screen.json", `{"namespace":"hud",
	 "my_side":{"type":"image","texture":"textures/side/window","size":[100,"100%c"],"anchor_from":"right_middle","anchor_to":"right_middle",
	  "bindings":[{"binding_name":"#objective_sidebar_name"},{"binding_type":"view","source_property_name":"(not ((#objective_sidebar_name - 'side:') = #objective_sidebar_name))","target_property_name":"#visible"}],
	  "controls":[{"rows":{"type":"stack_panel","size":["100%","100%c"],"controls":[
	   {"name":{"type":"label","text":"#t","size":["100%",10],"text_alignment":"center","shadow":true,"bindings":[{"binding_name":"#objective_sidebar_name"},{"binding_type":"view","source_property_name":"(#objective_sidebar_name - 'side:')","target_property_name":"#t"}]}},
	   {"line":{"type":"panel","size":["100%",10],"collection_index":0,"controls":[
	    {"icon":{"type":"image","texture":"textures/side/coin","size":[9,9],"anchor_from":"top_left","anchor_to":"top_left"}},
	    {"text":{"type":"label","text":"#player_name_sidebar","size":["100% - 12px",10],"offset":[12,0],"anchor_from":"top_left","anchor_to":"top_left","shadow":true,"bindings":[{"binding_name":"#player_name_sidebar","binding_type":"collection","binding_collection_name":"scoreboard_players"}]}}]}}]}}]},
	 "root_panel":{"modifications":[{"array_name":"controls","operation":"insert_back","value":[{"my_side@hud.my_side":{}}]}]}}`)
	write("pack/ui/scoreboards.json", `{"namespace":"scoreboard","scoreboard_sidebar/main":{"modifications":[{"array_name":"bindings","operation":"insert_back","value":[
	 {"binding_name":"#objective_sidebar_name"},{"binding_type":"view","source_property_name":"((#objective_sidebar_name - 'side:') = #objective_sidebar_name)","target_property_name":"#visible"}]}]}}`)
	game, err := ReadDir(filepath.Join(dir, "game"))
	if err != nil {
		t.Fatal(err)
	}
	pack, err = ReadDir(filepath.Join(dir, "pack"))
	if err != nil {
		t.Fatal(err)
	}
	return game, pack
}

func TestSidebar(t *testing.T) {
	game, pack := testSidePack(t)
	res, err := Convert(&Input{Packs: []*Source{pack}, GameUI: game, DrawScreens: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Side == nil {
		t.Fatalf("no sidebar: %v", res.Stats.Missing)
	}
	if len(res.SideMarkers) != 1 || res.SideMarkers[0] != "side:" {
		t.Errorf("markers %q", res.SideMarkers)
	}
	files := unzipAll(t, res.Zip)
	// Stand-ins for the client's text sheets: every letter a filled 5 x 7 box.
	for _, n := range []string{"ascii.png", "nonlatin_european.png"} {
		img := image.NewNRGBA(image.Rect(0, 0, 128, 128))
		for y := 0; y < 128; y++ {
			for x := 0; x < 128; x++ {
				if x%8 < 5 && y%8 < 7 {
					img.SetNRGBA(x, y, color.NRGBA{255, 255, 255, 255})
				}
			}
		}
		var buf bytes.Buffer
		png.Encode(&buf, img)
		files["assets/minecraft/textures/font/"+n] = buf.Bytes()
	}
	r := newFontSim(t, files)
	v, why := res.Side.View(&SideData{Title: "side:§6My Server", Lines: []SideLine{{"§a$5", "1"}}})
	if v == nil {
		t.Fatalf("not drawn: %s", why)
	}
	if v.W != 100 || v.H != 20 {
		t.Errorf("size %dx%d, want 100x20", v.W, v.H)
	}
	// Placed at the right middle at any GUI scale, with no background of the client's.
	bg := color.NRGBA{100, 150, 200, 255}
	for _, scr := range [][3]int{{427, 240, 3}, {640, 360, 2}, {960, 540, 1}, {320, 239, 4}} {
		gw, gh, s := scr[0], scr[1], scr[2]
		img, back := r.drawSide(v, gw, gh, s, bg)
		if back != 0 {
			t.Errorf("background %d wide", back)
		}
		box := image.Rect((gw-100)*s, (gh/2-10)*s, gw*s, (gh/2+10)*s)
		if c := img.NRGBAAt(box.Min.X, box.Min.Y); c == bg {
			t.Errorf("%v: nothing at the top left corner", scr)
		}
		if c := img.NRGBAAt(box.Max.X-1, box.Max.Y-1); c == bg {
			t.Errorf("%v: nothing at the bottom right corner", scr)
		}
		for y := 0; y < gh*s; y++ {
			for x := 0; x < gw*s; x++ {
				if !(image.Point{x, y}).In(box) && img.NRGBAAt(x, y) != bg {
					t.Fatalf("%v: drawn outside at %d,%d", scr, x, y)
				}
			}
		}
	}
	// A changed line changes only itself.
	v2, _ := res.Side.View(&SideData{Title: "side:§6My Server", Lines: []SideLine{{"§a$6", "1"}}})
	diff := 0
	for i := range v.Lines {
		a, _ := json.Marshal(v.Lines[i])
		b, _ := json.Marshal(v2.Lines[i])
		if string(a) != string(b) {
			diff++
		}
	}
	if diff != 1 || len(v.Lines) != len(v2.Lines) {
		t.Errorf("%d lines changed, want 1", diff)
	}
	// Without the marker the game's sidebar shows, which the client draws itself.
	if v, why := res.Side.View(&SideData{Title: "Other", Lines: []SideLine{{"a", "1"}}}); v != nil || why != "" {
		t.Errorf("the game's own sidebar is drawn: %v %q", v, why)
	}
	// The pack alone, without the game's files: its own control is drawn all the same.
	res, err = Convert(&Input{Packs: []*Source{pack}, DrawScreens: true})
	if err != nil || res.Side == nil {
		t.Fatal("no sidebar without the game's files", err)
	}
	if v, why := res.Side.View(&SideData{Title: "side:§6My Server", Lines: []SideLine{{"§a$5", "1"}}}); v == nil {
		t.Errorf("without the game's files: not drawn: %s", why)
	}
	if v, why := res.Side.View(&SideData{Title: "Other"}); v != nil || why != "" {
		t.Errorf("without the game's files and the marker: %v %q", v, why)
	}
}

// TestSidebarRestyled: a pack that only changes the game's own control.
func TestSidebarRestyled(t *testing.T) {
	game, pack := testSidePack(t)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "ui"), 0o755)
	os.WriteFile(filepath.Join(dir, "ui/scoreboards.json"), []byte(`{"namespace":"scoreboard","scoreboard_sidebar/main":{"texture":"textures/side/window","alpha":1.0}}`), 0o644)
	restyle, err := ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	// testSidePack's pictures, without its HUD
	for n := range pack.files {
		if strings.HasPrefix(n, "ui/") {
			delete(pack.files, n)
		}
	}
	res, err := Convert(&Input{Packs: []*Source{pack, restyle}, GameUI: game, DrawScreens: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Side == nil {
		t.Fatalf("no sidebar: %v", res.Stats.Missing)
	}
	fonts := readCheckPack(t, res.Zip)
	for n := 0; n <= 20; n++ {
		d := &SideData{Title: "Title"}
		for i := 0; i < n; i++ {
			d.Lines = append(d.Lines, SideLine{"Line number " + strconv.Itoa(i), strconv.Itoa(i)})
		}
		v, why := res.Side.View(d)
		if v == nil {
			t.Fatalf("%d lines: not drawn: %s", n, why)
		}
		if want := 10 + 10*min(n, SideMaxLines); v.H != want {
			t.Errorf("%d lines: %d high, want %d", n, v.H, want)
		}
		if len(v.Lines) > SideMaxLines {
			t.Errorf("%d lines sent", len(v.Lines))
		}
		// Every character sent has a glyph in its font.
		for _, line := range append([][]DrawRun{v.Title}, v.Lines...) {
			for _, run := range line {
				for _, r := range run.Text {
					if _, ok := fonts.font(run.Font)[r]; !ok && r != ' ' {
						t.Fatalf("%d lines: %U has no glyph in %s", n, r, run.Font)
					}
				}
			}
		}
	}
}

// TestSidebarPreview draws a real pack's sidebar at GUI scales 2 and 3.
//
//	DELTA_SIDE_PACK   an unpacked Bedrock pack
//	DELTA_SIDE_SAMPLE a JSON file {"Title", "Lines": [{"Name", "Score"}]}
//	DELTA_SIDE_OUT    where to write scale2.png and scale3.png
//	DELTA_UI_GAME, DELTA_UI_ASCII as for TestDrawScreensPreview
func TestSidebarPreview(t *testing.T) {
	packDir, sample, out := os.Getenv("DELTA_SIDE_PACK"), os.Getenv("DELTA_SIDE_SAMPLE"), os.Getenv("DELTA_SIDE_OUT")
	if packDir == "" || sample == "" || out == "" {
		t.Skip("DELTA_SIDE_PACK, DELTA_SIDE_SAMPLE and DELTA_SIDE_OUT not set")
	}
	src, err := ReadDir(packDir)
	if err != nil {
		t.Fatal(err)
	}
	var game *Source
	if g := os.Getenv("DELTA_UI_GAME"); g != "" {
		game, _ = ReadDir(g)
	}
	res, err := Convert(&Input{Packs: []*Source{src}, DrawScreens: true, GameUI: game})
	if err != nil {
		t.Fatal(err)
	}
	if res.Side == nil {
		t.Fatalf("no sidebar: %v", res.Stats.Missing)
	}
	files := unzipAll(t, res.Zip)
	for _, n := range []string{"ascii.png", "nonlatin_european.png"} {
		if b, err := os.ReadFile(filepath.Join(os.Getenv("DELTA_UI_ASCII"), n)); err == nil {
			files["assets/minecraft/textures/font/"+n] = b
		}
	}
	raw, err := os.ReadFile(sample)
	if err != nil {
		t.Fatal(err)
	}
	var d SideData
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	v, why := res.Side.View(&d)
	if v == nil {
		t.Fatalf("not drawn: %q", why)
	}
	runs := len(v.Title)
	for _, l := range v.Lines {
		runs += len(l)
	}
	t.Logf("%dx%d, %d lines, %d runs, markers %q, %d glyphs in %d bytes, fonts to %d, pack %d bytes", v.W, v.H, len(v.Lines), runs, res.SideMarkers, res.Side.at.Glyphs, res.Side.at.Bytes, res.Side.maxDY, len(res.Zip))
	r := newFontSim(t, files)
	for _, s := range []int{2, 3} {
		img, back := r.drawSide(v, 1280/s, 720/s, s, color.NRGBA{120, 167, 255, 255})
		if back != 0 {
			t.Errorf("background %d wide", back)
		}
		writePNG(t, filepath.Join(out, "scale"+strconv.Itoa(s)+".png"), img)
	}
}
