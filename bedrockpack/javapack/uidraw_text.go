package javapack

import (
	"strings"
	"sync"
	"unicode"
)

// Text on drawn screens: measured with the Java client's own glyph widths (uidraw_font_gen.go),
// wrapped like a Bedrock label, and cut into runs of one colour and style.

// lineHeight is the distance between the lines of a label.
const lineHeight = 10

var uiWidths = sync.OnceValue(func() map[rune]int {
	m := map[rune]int{}
	adv := []rune(uiFontAdvances)
	for i, r := range []rune(uiFontChars) {
		m[r] = int(adv[i] - '0')
	}
	return m
})

var uiUniWidths = sync.OnceValue(func() map[rune]int {
	m := map[rune]int{}
	adv := []rune(uiUniAdvances)
	for i, r := range []rune(uiUniChars) {
		m[r] = int(adv[i] - '0')
	}
	return m
})

// glyphKnown reports whether the shifted text fonts have r.
func glyphKnown(r rune) bool { _, ok := uiWidths()[r]; return ok }

// uniGlyph reports whether r is a symbol drawn with the client's unifont (not shifted).
func uniGlyph(r rune) bool { _, ok := uiUniWidths()[r]; return ok && !glyphKnown(r) }

// smallText is the small text's size against the client's (the fonts delta:us*, 6 pixels tall).
const smallText = 0.75

// smallLineHeight is the distance between the lines of a label in small text.
const smallLineHeight = 8

// largeText is the large text's size against the client's (the fonts delta:ul*, 12 pixels
// tall), for screens laid out bigger than the pack's sizes.
const largeText = 1.5

// largeLineHeight is the distance between the lines of a label in large text.
const largeLineHeight = 15

// Text sizes: the client's 8 pixel text, the small text and the large text; with the number of
// the letters above them (uidraw_face.go).
const (
	textNormal = iota
	textSmall
	textLarge
)

// smallAdvance is what the client makes of an advance a of the 8 pixel text at 6 pixels.
func smallAdvance(a int) int { return int(0.5+float64(a-1)*smallText) + 1 }

// largeAdvance is what the client makes of an advance a of the 8 pixel text at 12 pixels.
func largeAdvance(a int) int { return int(0.5+float64(a-1)*largeText) + 1 }

// sizedLineHeight is the distance between a label's lines in text of size ts.
func sizedLineHeight(ts int) int {
	switch sizeOf(ts) {
	case textSmall:
		return smallLineHeight
	case textLarge:
		return largeLineHeight
	}
	return lineHeight
}

func runeAdvance(r rune, bold bool, ts int) int {
	if f := faceOf(ts); f != nil {
		if w, ok := f.adv[sizeOf(ts)][r]; ok {
			if bold {
				w++
			}
			return w
		}
		ts = sizeOf(ts)
	}
	w, ok := uiWidths()[r]
	if ok && ts == textSmall {
		w = smallAdvance(w)
	} else if ok && ts == textLarge {
		w = largeAdvance(w)
	}
	if !ok {
		w, ok = uiUniWidths()[r]
	}
	if !ok {
		w = 6
	}
	// The client gives a bold space its extra pixel as well.
	if bold {
		w++
	}
	return w
}

// textWidth is the width of a text with § codes.
func textWidth(s string, small int) int {
	w, bold := 0, false
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		if rs[i] == '§' && i+1 < len(rs) {
			switch c := rs[i+1]; c {
			case 'l':
				bold = true
			case 'r':
				bold = false
			}
			i++
			continue
		}
		w += runeAdvance(rs[i], bold, small)
	}
	return w
}

// wrapText cuts a label's text into lines no wider than w (w < 1: only at line breaks). The
// formatting in force at a cut goes on with the next line.
func wrapText(s string, w float64, small int) []string {
	var out []string
	for _, para := range strings.Split(s, "\n") {
		if w < 1 || textWidth(para, small) <= int(w+0.5) {
			out = append(out, para)
			continue
		}
		words := strings.Split(para, " ")
		line := ""
		for _, word := range words {
			try := word
			if line != "" {
				try = line + " " + word
			}
			if textWidth(try, small) <= int(w+0.5) || line == "" {
				line = try
				continue
			}
			out = append(out, line)
			line = lastFormat(line) + word
		}
		out = append(out, line)
	}
	return out
}

// lastFormat is the § codes in force at the end of s.
func lastFormat(s string) string {
	col, style := "", ""
	rs := []rune(s)
	for i := 0; i+1 < len(rs); i++ {
		if rs[i] != '§' {
			continue
		}
		c := rs[i+1]
		switch {
		case c == 'r':
			col, style = "", ""
		case c == 'l' || c == 'o' || c == 'k':
			style += "§" + string(c)
		default:
			col = "§" + string(c)
		}
		i++
	}
	return col + style
}

// labelSize is the size of a label's text: its widest line and its lines' height, wrapped at w
// when w > 0.
func labelSize(s string, w float64, small int) (float64, float64) {
	lines := wrapText(s, w, small)
	mw := 0
	for _, l := range lines {
		mw = max(mw, textWidth(l, small))
	}
	return float64(mw), float64(len(lines) * sizedLineHeight(small))
}

// TextRun is a piece of text of one style.
type TextRun struct {
	Text   string
	Color  uint32 // 0xRRGGBB
	Bold   bool
	Italic bool
	Width  int
	Uni    bool // symbols drawn with the client's unifont
}

// bedrockColour are the colours of § codes as a Bedrock client draws them.
var bedrockColour = map[rune]uint32{
	'0': 0x000000, '1': 0x0000AA, '2': 0x00AA00, '3': 0x00AAAA, '4': 0xAA0000, '5': 0xAA00AA,
	'6': 0xFFAA00, '7': 0xC6C6C6, '8': 0x555555, '9': 0x5555FF, 'a': 0x55FF55, 'b': 0x55FFFF,
	'c': 0xFF5555, 'd': 0xFF55FF, 'e': 0xFFFF55, 'f': 0xFFFFFF, 'g': 0xDDD605, 'h': 0xE3D4D1,
	'i': 0xCECACA, 'j': 0x443A3B, 'm': 0x971607, 'n': 0xB4684D, 'p': 0xDEB12D, 'q': 0x47A036,
	's': 0x2CBAA8, 't': 0x21497B, 'u': 0x9A5CC6, 'v': 0xEB7114,
}

// hudGray is §7 in the sidebar, as a real client (1.26.60) draws it there.
const hudGray = 0xAAAAAA

// textRuns cuts a text with § codes into runs; base is the label's colour.
func textRuns(s string, base uint32) []TextRun {
	var out []TextRun
	cur := TextRun{Color: base}
	var sb strings.Builder
	flush := func() {
		if sb.Len() > 0 {
			cur.Text = sb.String()
			cur.Width = textWidth(cur.Text, textNormal)
			if cur.Bold {
				cur.Width = 0
				for _, r := range cur.Text {
					cur.Width += runeAdvance(r, true, textNormal)
				}
			}
			out = append(out, cur)
			sb.Reset()
		}
	}
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		if rs[i] == '§' && i+1 < len(rs) {
			c := rs[i+1]
			i++
			flush()
			switch {
			case c == 'r':
				cur = TextRun{Color: base}
			case c == 'l':
				cur.Bold = true
			case c == 'o':
				cur.Italic = true
			case c == 'k':
			default:
				if col, ok := bedrockColour[c]; ok {
					cur.Color = col // Bedrock keeps bold and italic over a colour
				}
			}
			continue
		}
		sb.WriteRune(rs[i])
	}
	flush()
	return out
}

// DropUnassigned removes the characters Unicode has not assigned (packs end texts with U+FB10
// and the like as an invisible marker: Bedrock draws nothing for them, Java a box). Private use
// characters stay: a pack's glyph sheets draw them.
func DropUnassigned(s string) string {
	keep := func(r rune) bool {
		return r < 0x80 || unicode.Is(unicode.Co, r) || unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.P, unicode.S, unicode.Z, unicode.Cc, unicode.Cf)
	}
	for _, r := range s {
		if !keep(r) {
			return strings.Map(func(r rune) rune {
				if keep(r) {
					return r
				}
				return -1
			}, s)
		}
	}
	return s
}
