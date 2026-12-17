package jsonui

import (
	"fmt"
	"io"
	"strings"
)

// LoadLang reads texts/<lang>.lang of packs (bottom first; later packs win).
func LoadLang(packs []Pack, lang string) map[string]string {
	out := map[string]string{}
	for _, p := range packs {
		b, ok := p.File("texts/" + lang + ".lang")
		if !ok {
			continue
		}
		s := strings.TrimPrefix(string(b), "\ufeff")
		for _, line := range strings.Split(s, "\n") {
			line, _, _ = strings.Cut(line, "\t#")
			line = strings.TrimRight(strings.TrimRight(line, "\r\n"), "\t")
			if strings.HasPrefix(line, "#") {
				continue
			}
			if k, v, ok := strings.Cut(line, "="); ok {
				out[strings.TrimSpace(k)] = v
			}
		}
	}
	return out
}

// Options for RunForm.
type Options struct {
	Screen   string // default server_form.third_party_server_screen
	Frames   int    // default 6
	Fonts    Fonts
	Textures Textures
	Lang     map[string]string
	Data     Data
	// FormTextGlobal answers #form_text as a global as well.
	FormTextGlobal bool
}

// RunForm builds the form screen for form at a window of w x h pixels, opens the form and runs
// frames until it settles.
func RunForm(d *Defs, form map[string]any, w, h int, o Options) (*Screen, error) {
	gs := GUIScale(w, h)
	uw, uh := UIUnits(w, h, gs)
	return RunFormUnits(d, form, uw, uh, gs, o)
}

// RunFormUnits is RunForm on a screen of uw x uh UI units at GUI scale gs.
func RunFormUnits(d *Defs, form map[string]any, uw, uh float64, gs int, o Options) (*Screen, error) {
	if o.Screen == "" {
		o.Screen = "server_form.third_party_server_screen"
	}
	if o.Frames == 0 {
		o.Frames = 6
	}
	s := NewScreen(d, NewForm(form), uw, uh)
	s.Lang, s.Data, s.FormTextGlobal = o.Lang, o.Data, o.FormTextGlobal
	o.Fonts.GUIScale = gs
	s.Layout = &Layout{Fonts: o.Fonts, Textures: o.Textures}
	if err := s.Build(o.Screen); err != nil {
		return nil, err
	}
	s.OpenForm()
	s.Run(o.Frames)
	return s, nil
}

// Dump writes every control (built ones, in tree order) as the cross-check's controls.tsv:
// path, type, visible, x, y, w, h, frame created.
func (s *Screen) Dump(w io.Writer) {
	fmt.Fprint(w, "path\ttype\tvisible\tx\ty\tw\th\tframe_created\n")
	s.Root.Walk(func(c *Control) {
		v := 0
		if c.Visible {
			v = 1
		}
		created := fmt.Sprint(c.CreatedIn)
		fmt.Fprintf(w, "%s\t%s\t%d\t%.1f\t%.1f\t%.1f\t%.1f\t%s\n", c.Path(), c.Type, v, c.Rect[0], c.Rect[1], c.Rect[2], c.Rect[3], created)
	})
}
