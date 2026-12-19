package jsonui

import (
	"math"
	"regexp"
	"strings"
	"unicode"
)

// Text measuring: the caller gives the font's advances (Font); wrapping, formatting codes and
// localization follow the game.

// LineH is a text line's height without line_padding.
const LineH = 10

const spaceW = 4
const bigW = 32767

// FontSize is the factor of each font_size.
var FontSize = map[string]float64{"small": 0.5, "normal": 1, "large": 2, "extra_large": 4}

// Font gives glyph advances in UI units.
type Font interface {
	// Advance is a character's advance; uni: the string is drawn from the unicode pages.
	Advance(r rune, uni bool) float64
	// NeedsUnicode reports whether a string is drawn whole from the unicode pages.
	NeedsUnicode(s string) bool
}

// Fonts are the fonts labels use: Smooth (nil: Default) for font_type smooth when GUIScale > 1.
// LineH is a text line's height (0: the game's LineH), for a caller that draws text at another
// size than it lays it out.
type Fonts struct {
	Default, Smooth Font
	GUIScale        int
	LineH           float64
}

func (f *Fonts) lineH() float64 {
	if f.LineH > 0 {
		return f.LineH
	}
	return LineH
}

func (f *Fonts) of(c *Control) Font {
	if Text(TextProp(c, "font_type")) == "smooth" && f.GUIScale > 1 && f.Smooth != nil {
		return f.Smooth
	}
	return f.Default
}

// Run is one character with its format.
type Run struct {
	R                 rune
	Color             [3]uint8
	Bold, Italic, Obf bool
}

// Colors are the § colour codes.
var Colors = map[rune][3]uint8{
	'0': {0, 0, 0}, '1': {0, 0, 170}, '2': {0, 170, 0}, '3': {0, 170, 170}, '4': {170, 0, 0}, '5': {170, 0, 170},
	'6': {255, 170, 0}, '7': {170, 170, 170}, '8': {85, 85, 85}, '9': {68, 127, 255}, 'a': {85, 255, 85},
	'b': {85, 255, 255}, 'c': {255, 85, 85}, 'd': {255, 85, 255}, 'e': {255, 255, 85}, 'f': {255, 255, 255},
	'g': {222, 214, 5}, 'h': {227, 212, 209}, 'i': {206, 202, 202}, 'j': {68, 58, 59}, 'm': {238, 34, 44},
	'n': {180, 104, 77}, 'p': {222, 177, 45}, 'q': {17, 160, 54}, 's': {44, 186, 168}, 't': {33, 73, 123},
	'u': {154, 92, 198}, 'v': {236, 114, 20}, 'w': {140, 179, 255},
}

// Runs applies the § codes of text; base is the label's colour. A colour keeps bold, italic and
// obfuscated; an unknown code takes both characters; a lone § at the end is drawn.
func Runs(text string, base [3]uint8) []Run {
	var out []Run
	col, bold, ital, obf := base, false, false, false
	rs := []rune(text)
	for i := 0; i < len(rs); i++ {
		if rs[i] == '§' && i+1 < len(rs) {
			c := rs[i+1]
			i++
			if cc, ok := Colors[c]; ok {
				col = cc
			} else {
				switch c {
				case 'l':
					bold = true
				case 'o':
					ital = true
				case 'k':
					obf = true
				case 'r':
					col, bold, ital, obf = base, false, false, false
				}
			}
			continue
		}
		out = append(out, Run{rs[i], col, bold, ital, obf})
	}
	return out
}

func runsText(r []Run) string {
	b := make([]rune, len(r))
	for i := range r {
		b[i] = r[i].R
	}
	return string(b)
}

// Width is a line's width before rounding up.
func Width(f Font, runs []Run, uni bool) float64 {
	w := 0.0
	for _, r := range runs {
		a := f.Advance(r.R, uni)
		w += a
		if r.Bold && a > 0 {
			if uni {
				w += 0.5
			} else {
				w++
			}
		}
	}
	return w
}

func isWide(cp rune) bool {
	return (0x2E80 <= cp && cp <= 0x303E) || (0x3041 <= cp && cp <= 0x33FF) || (0x3400 <= cp && cp <= 0x9FFF) ||
		(0xF900 <= cp && cp <= 0xFAFF) || (0xFE10 <= cp && cp <= 0xFE19) || (0xFE30 <= cp && cp <= 0xFE6F) ||
		(0xFF01 <= cp && cp <= 0xFF60) || (0xFFE0 <= cp && cp <= 0xFFE6)
}

func isCJK(cp rune) bool { return isWide(cp) || (0xAC00 <= cp && cp <= 0xD7A3) }

// Wrap cuts text into lines: words, then long words split with a hyphen, then "..." on the last
// line that fits maxH. maxW, maxH < 0: no limit.
func Wrap(f Font, text string, base [3]uint8, maxW, maxH, scale, pad float64, hyphen bool) [][]Run {
	return WrapH(f, text, base, maxW, maxH, scale, pad, hyphen, LineH)
}

// WrapH is Wrap with lines lineH high.
func WrapH(f Font, text string, base [3]uint8, maxW, maxH, scale, pad float64, hyphen bool, lineH float64) [][]Run {
	runs := Runs(text, base)
	W := float64(bigW)
	if maxW >= 0 {
		W = math.Trunc(maxW)
	}
	uni := f.NeedsUnicode(runsText(runs))
	wid := func(r []Run) float64 { return math.Ceil(Width(f, r, uni)*scale - 1e-6) }
	var toks [][]Run
	var cur []Run
	for _, r := range runs {
		if r.R == ' ' || r.R == '\n' {
			if len(cur) > 0 {
				toks = append(toks, cur)
				cur = nil
			}
			toks = append(toks, []Run{r})
		} else {
			cur = append(cur, r)
		}
	}
	if len(cur) > 0 {
		toks = append(toks, cur)
	}
	join := func(a, b []Run) []Run { return append(append([]Run{}, a...), b...) }
	var lines [][]Run
	cur = nil
	swallow := false
	for _, t := range toks {
		c := t[0].R
		if c == '\n' {
			if swallow {
				swallow = false
				continue
			}
			lines = append(lines, cur)
			cur = nil
			continue
		}
		swallow = false
		switch {
		case wid(join(cur, t)) <= W:
			cur = join(cur, t)
		case c == ' ':
			lines = append(lines, cur)
			cur, swallow = nil, true
		case wid(t) > W:
			for i, r := range t {
				var nxt rune
				if i+1 < len(t) {
					nxt = t[i+1].R
				}
				var hy []Run
				if hyphen && nxt != 0 && !(r.R == '-' || r.R == ' ' || nxt == '-' || nxt == ' ' || isCJK(r.R) || isCJK(nxt)) {
					h := r
					h.R = '-'
					hy = []Run{h}
				}
				if len(cur) > 0 && wid(join(join(cur, []Run{r}), hy)) > W {
					p := cur[len(cur)-1].R
					if hyphen && p != '-' && p != ' ' && r.R != '-' && r.R != ' ' && !isCJK(p) && !isCJK(r.R) {
						h := cur[len(cur)-1]
						h.R = '-'
						cur = join(cur, []Run{h})
					} else if p == ' ' {
						cur = cur[:len(cur)-1]
					}
					lines = append(lines, cur)
					cur = nil
				}
				cur = join(cur, []Run{r})
			}
		default:
			if len(cur) > 0 && cur[len(cur)-1].R == ' ' {
				cur = cur[:len(cur)-1]
			}
			lines = append(lines, cur)
			cur = append([]Run{}, t...)
		}
	}
	lines = append(lines, cur)
	if maxH >= 0 {
		n := 1
		for n < len(lines) && (8+float64(n)*(lineH+pad))*scale <= maxH {
			n++
		}
		if n < len(lines) {
			lines = lines[:n]
			last := lines[n-1]
			var fmtRun Run
			if len(last) > 0 {
				fmtRun = last[len(last)-1]
			} else if len(runs) > 0 {
				fmtRun = runs[0]
			}
			fmtRun.R = '.'
			dots := []Run{fmtRun, fmtRun, fmtRun}
			for len(last) > 0 && wid(join(last, dots)) > W {
				last = last[:len(last)-1]
			}
			lines[n-1] = join(last, dots)
		}
	}
	return lines
}

var locKey = regexp.MustCompile(`^[0-9A-Za-z._-]*`)

// Localize looks a text up the way the game does: without '%' the whole text is a key; with one,
// every '%' starts a key of [0-9A-Za-z._-]; a missing key is written without its '%', and the
// character that ended it as it is ("%%" gives "%").
func Localize(t string, lang map[string]string) string {
	look := func(k string) (string, bool) {
		if v, ok := lang[k]; ok {
			return v, true
		}
		v, ok := lang[strings.ToLower(k)]
		return v, ok
	}
	if !strings.Contains(t, "%") {
		if v, ok := look(t); ok {
			return v
		}
		return t
	}
	var b strings.Builder
	for i := 0; i < len(t); {
		if t[i] != '%' {
			b.WriteByte(t[i])
			i++
			continue
		}
		k := locKey.FindString(t[i+1:])
		v, ok := "", false
		if k != "" {
			v, ok = look(k)
		}
		if ok {
			b.WriteString(v)
		} else {
			b.WriteString(k)
		}
		i += 1 + len(k)
		if i < len(t) {
			_, sz := firstRune(t[i:])
			b.WriteString(t[i : i+sz])
			i += sz
		}
	}
	return b.String()
}

func firstRune(s string) (rune, int) {
	for i, r := range s {
		_ = i
		return r, len(string(r))
	}
	return 0, 0
}

// LabelText is the text a label shows (localized).
func (s *Screen) LabelText(c *Control) string {
	t, isStr := c.Props["text"].(string)
	if !isStr {
		if _, has := c.Props["text"]; has {
			return ""
		}
	}
	if strings.HasPrefix(t, "#") {
		v, ok := c.Bag[t]
		if (!ok || v == nil) && !fedByBinding(c, t) {
			for p := c.Parent; p != nil && (!ok || v == nil); p = p.Parent {
				v, ok = p.Bag[t]
			}
		}
		vs, isS := v.(string)
		if !isS {
			return ""
		}
		return s.loc(c, vs)
	}
	return s.loc(c, t)
}

func fedByBinding(c *Control, t string) bool {
	for _, l := range c.Bindings {
		for _, b := range l {
			if b.Type != 0 && (t == b.Target || t == b.Name || t == b.Override) {
				return true
			}
		}
	}
	return false
}

func (s *Screen) loc(c *Control, t string) string {
	if v, has := c.Props["localize"]; has && !Truthy(v) {
		return t
	}
	return Localize(t, s.Lang)
}

// TextProp is a text setting of a label: the bound-property applier writes #font_type,
// #font_scale_factor and #text_alignment straight into the text component, so a bound value
// beats the control's own.
func TextProp(c *Control, k string) any {
	if v, ok := c.Bag["#"+k]; ok && v != nil {
		return v
	}
	return c.Props[k]
}

// FontScale is a label's text scale.
func FontScale(c *Control) float64 {
	sc := 1.0
	switch v := TextProp(c, "font_scale_factor").(type) {
	case float64:
		sc = v
	case string:
		sc = Num(v)
		if sc == 0 && strings.TrimSpace(v) != "0" {
			sc = 1
		}
	}
	fs := c.PropStr("font_size")
	if fs == "" {
		fs = "normal"
	}
	f, ok := FontSize[fs]
	if !ok {
		f = 1
	}
	return sc * f
}

// LinePad is a label's line_padding.
func LinePad(c *Control) float64 { f, _ := c.Props["line_padding"].(float64); return f }

// LabelColor is a label's colour.
func LabelColor(c *Control) [3]uint8 {
	if v := ColorValue(c); v != nil {
		var o [3]uint8
		for i := 0; i < 3; i++ {
			f, ok := v[i].(float64)
			if !ok {
				return [3]uint8{255, 255, 255}
			}
			o[i] = uint8(math.Max(0, math.Min(255, math.Trunc(f*255+0.5))))
		}
		return o
	}
	return [3]uint8{255, 255, 255}
}

// LabelLines are a label's wrapped lines as the layout measured them, with whether the string is
// drawn from the unicode pages, its scale and line padding.
func (s *Screen) LabelLines(c *Control) ([][]Run, bool, float64, float64) {
	l := s.Layout
	f := l.Fonts.of(c)
	sc, pad := FontScale(c), LinePad(c)
	spec := l.spec(c)
	lim := [2]float64{-1, -1}
	for ax := 0; ax < 2; ax++ {
		if !hasKind(spec[ax], kDefault) && c.sizeOK[ax] {
			lim[ax] = c.size[ax]
		}
		if c.max != nil {
			mx := c.max[ax]
			ok := len(mx) > 0
			for _, t := range mx {
				if t.kind != kPx && t.kind != kPct {
					ok = false
				}
			}
			if ok {
				ps := 0.0
				if c.Parent != nil && c.Parent.sizeOK[ax] {
					ps = c.Parent.size[ax]
				}
				v := 0.0
				for _, t := range mx {
					if t.kind == kPct {
						v += t.v * ps
					} else {
						v += t.v
					}
				}
				if lim[ax] < 0 || v < lim[ax] {
					lim[ax] = v
				}
			}
		}
	}
	txt := s.LabelText(c)
	lines := WrapH(f, txt, LabelColor(c), lim[0], lim[1], sc, pad, !Truthy(c.Props["hide_hyphen"]), l.Fonts.lineH())
	return lines, f.NeedsUnicode(txt), sc, pad
}

// ColorValue is the colour a label or image is drawn with: a bound #color (the bound-property
// applier writes it into the sprite and the text component), else the control's color, which may
// name a property ("#my_color"); nil when none is a colour array.
func ColorValue(c *Control) []any {
	if v, ok := c.Bag["#color"].([]any); ok && len(v) >= 3 {
		return v
	}
	switch v := c.Props["color"].(type) {
	case []any:
		if len(v) >= 3 {
			return v
		}
	case string:
		if strings.HasPrefix(v, "#") {
			if b, ok := c.Bag[v].([]any); ok && len(b) >= 3 {
				return b
			}
		}
	}
	return nil
}

// maxTexturePath: the bound-property applier copies a #texture into a 1024-byte buffer and drops
// a longer path (the sprite keeps the texture it had).
const maxTexturePath = 1023

// TexturePath is the texture an image shows.
func TexturePath(c *Control) string {
	if v, ok := c.Bag["#texture"]; ok {
		if s, _ := v.(string); len(s) <= maxTexturePath {
			return s
		}
		t, _ := c.Props["texture"].(string)
		if strings.HasPrefix(t, "#") {
			return ""
		}
		return t
	}
	t, _ := c.Props["texture"].(string)
	if strings.HasPrefix(t, "#") {
		s, _ := c.Bag[t].(string)
		return s
	}
	return t
}

// asciiOnly reports whether every rune is below 128 (a fast path for fonts).
func asciiOnly(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII {
			return false
		}
	}
	return true
}

var _ = asciiOnly

// LabelLineStep is how far apart a label's lines are, in UI units: (line height + line_padding)
// times its font scale, as the layout measures the label.
func (s *Screen) LabelLineStep(c *Control) float64 {
	return (s.Layout.Fonts.lineH() + LinePad(c)) * FontScale(c)
}

// LineString writes one wrapped line back as text with § codes, so a drawer that reads § codes
// draws the runs as the engine formatted them: each change of colour or format starts a code
// (§r and the formats again when one is switched off), the label's own colour being no code.
func LineString(runs []Run, base [3]uint8) string {
	rev := map[[3]uint8]rune{}
	for k, v := range Colors {
		if old, ok := rev[v]; !ok || k < old {
			rev[v] = k
		}
	}
	var b strings.Builder
	col, bold, ital, obf := base, false, false, false
	for _, r := range runs {
		if (bold && !r.Bold) || (ital && !r.Italic) || (obf && !r.Obf) || (r.Color != col && r.Color == base) {
			b.WriteString("§r")
			col, bold, ital, obf = base, false, false, false
		}
		if r.Color != col {
			if k, ok := rev[r.Color]; ok {
				b.WriteRune('§')
				b.WriteRune(k)
			}
			col = r.Color
		}
		if r.Bold && !bold {
			b.WriteString("§l")
			bold = true
		}
		if r.Italic && !ital {
			b.WriteString("§o")
			ital = true
		}
		if r.Obf && !obf {
			b.WriteString("§k")
			obf = true
		}
		b.WriteRune(r.R)
	}
	return b.String()
}
