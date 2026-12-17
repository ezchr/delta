// jsonui-dump lays out a server form with resource packs and writes every control the engine
// built (path, type, visible, rect) as controls.tsv, for comparing the engine with another
// implementation of the same screen.
//
//	jsonui-dump --packs base1;base2;pack --form form.json [--size 1920x1080] [--metrics font.tsv] --out dir
//
// Packs are folders, bottom first. form.json is a form packet's JSON, or a list of them each
// with a "name" (one sub folder per form). --metrics is a font table, one line per character:
// codepoint (hex), advance on the ASCII sheets ("" when the sheets lack it), advance on the
// unicode pages, smooth advance; without it every glyph is 6 wide.
package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ezchr/delta/bedrockpack/jsonui"
)

type dirPack struct {
	root  string
	lists map[string]map[string]bool
}

// File finds a file by exact case, as the game does.
func (d *dirPack) File(name string) ([]byte, bool) {
	p := filepath.Join(d.root, filepath.FromSlash(name))
	if !d.exact(p) {
		return nil, false
	}
	b, err := os.ReadFile(p)
	return b, err == nil
}

func (d *dirPack) exact(p string) bool {
	dir, n := filepath.Split(p)
	l, ok := d.lists[dir]
	if !ok {
		l = map[string]bool{}
		ents, _ := os.ReadDir(dir)
		for _, e := range ents {
			l[e.Name()] = true
		}
		d.lists[dir] = l
	}
	return l[n]
}

type metrics struct {
	sheet, uni, smooth map[rune]float64
}

type sheetFont struct{ m *metrics }

func (f sheetFont) Advance(r rune, uni bool) float64 {
	if r == ' ' || r == 0xa0 {
		if uni {
			return 4
		}
		return 4
	}
	if uni || (r >= 0xE000 && r <= 0xF8FF) {
		if a, ok := f.m.uni[r]; ok {
			return a
		}
		return 4
	}
	if a, ok := f.m.sheet[r]; ok {
		return a
	}
	if a, ok := f.m.sheet[0]; ok {
		return a
	}
	return 6
}

func (f sheetFont) NeedsUnicode(s string) bool {
	for _, r := range s {
		if r <= 127 || r == 160 || (r >= 0xE000 && r <= 0xF8FF) {
			continue
		}
		if _, ok := f.m.sheet[r]; !ok {
			return true
		}
	}
	return false
}

type smoothFont struct{ m *metrics }

func (f smoothFont) Advance(r rune, uni bool) float64 {
	if a, ok := f.m.smooth[r]; ok {
		return a
	}
	return 4
}
func (smoothFont) NeedsUnicode(string) bool { return false }

func readMetrics(path string) *metrics {
	m := &metrics{sheet: map[rune]float64{}, uni: map[rune]float64{}, smooth: map[rune]float64{}}
	f, err := os.Open(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "metrics:", err)
		os.Exit(2)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		p := strings.Split(sc.Text(), "\t")
		if len(p) < 4 {
			continue
		}
		cp, err := strconv.ParseInt(p[0], 16, 32)
		if err != nil {
			continue
		}
		for i, tab := range []map[rune]float64{m.sheet, m.uni, m.smooth} {
			if p[i+1] != "" {
				v, _ := strconv.ParseFloat(p[i+1], 64)
				tab[rune(cp)] = v
			}
		}
	}
	return m
}

type textures struct{ packs []*dirPack }

func (t *textures) Size(path string) (int, int, bool) {
	if path == "" {
		return 0, 0, false
	}
	for i := len(t.packs) - 1; i >= 0; i-- {
		for _, e := range []string{".png", ".tga", ".jpg", ".jpeg"} {
			b, ok := t.packs[i].File(path + e)
			if !ok {
				continue
			}
			if e == ".tga" {
				if len(b) >= 18 {
					return int(binary.LittleEndian.Uint16(b[12:])), int(binary.LittleEndian.Uint16(b[14:])), true
				}
				continue
			}
			if c, _, err := image.DecodeConfig(strings.NewReader(string(b))); err == nil {
				return c.Width, c.Height, true
			}
		}
	}
	return 0, 0, false
}

func main() {
	packsArg := flag.String("packs", "", "pack folders, ';'-separated, bottom first")
	formArg := flag.String("form", "", "form JSON")
	size := flag.String("size", "1920x1080", "window size in pixels")
	screen := flag.String("screen", "server_form.third_party_server_screen", "screen element")
	met := flag.String("metrics", "", "font table")
	lang := flag.String("lang", "en_US", "language of the pack texts")
	only := flag.String("only", "", "comma list of form names")
	out := flag.String("out", "", "output folder")
	flag.Parse()
	var packs []jsonui.Pack
	var dps []*dirPack
	for _, p := range strings.Split(*packsArg, ";") {
		if p = strings.TrimSpace(p); p != "" {
			dp := &dirPack{root: p, lists: map[string]map[string]bool{}}
			dps = append(dps, dp)
			packs = append(packs, dp)
		}
	}
	var w, h int
	fmt.Sscanf(strings.ToLower(*size), "%dx%d", &w, &h)
	b, err := os.ReadFile(*formArg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	var raw any
	if err := json.Unmarshal(b, &raw); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	var forms []map[string]any
	single := false
	switch t := raw.(type) {
	case map[string]any:
		forms, single = []map[string]any{t}, true
	case []any:
		for _, f := range t {
			if m, ok := f.(map[string]any); ok {
				forms = append(forms, m)
			}
		}
	}
	keep := map[string]bool{}
	for _, n := range strings.Split(*only, ",") {
		if n != "" {
			keep[n] = true
		}
	}
	fonts := jsonui.Fonts{}
	if *met != "" {
		m := readMetrics(*met)
		fonts.Default, fonts.Smooth = sheetFont{m}, smoothFont{m}
	} else {
		fonts.Default = sheetFont{&metrics{sheet: map[rune]float64{0: 6}, uni: map[rune]float64{}}}
	}
	o := jsonui.Options{Screen: *screen, Fonts: fonts, Textures: &textures{dps}, Lang: jsonui.LoadLang(packs, *lang)}
	defs := jsonui.LoadDefs(packs)
	for _, f := range forms {
		name, _ := f["name"].(string)
		if name == "" {
			name = "form"
		}
		if len(keep) > 0 && !keep[name] {
			continue
		}
		s, err := jsonui.RunForm(defs, f, w, h, o)
		if err != nil {
			fmt.Fprintln(os.Stderr, name+":", err)
			continue
		}
		dir := *out
		if !single {
			dir = filepath.Join(*out, filepath.FromSlash(name))
		}
		os.MkdirAll(dir, 0o755)
		fh, err := os.Create(filepath.Join(dir, "controls.tsv"))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		bw := bufio.NewWriter(fh)
		s.Dump(bw)
		bw.Flush()
		fh.Close()
		os.WriteFile(filepath.Join(dir, "contentlog.txt"), []byte(strings.Join(s.Log, "\n")), 0o644)
		fmt.Printf("%s: %d controls, %d log lines\n", name, s.Created, len(s.Log))
	}
}
