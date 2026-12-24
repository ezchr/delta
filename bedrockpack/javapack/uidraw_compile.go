package javapack

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Compiling a laid-out screen (DrawList) into the lines of a dialog's body, with the glyphs of
// the atlas (uidraw_pack.go). Every line starts with its click areas (spaces that run a click
// event, as wide as the area under them), steps back to its start and draws its pictures and
// texts in order, each moved to its place with spaces; every line is exactly as wide as the
// screen plus one, so the client neither wraps nor narrows them.
//
// A glyph sits on the line it starts in, dy pixels below the line's top. Lines are drawn top to
// bottom, so a glyph that reaches into the next line would be drawn over by what that line draws
// first; such earlier glyphs are moved up to the later one's line (a bigger dy) when they
// overlap, as Canvas does.

// DrawRun is a piece of a line of one style.
type DrawRun struct {
	Text   string
	Font   string
	Color  uint32
	Bold   bool
	Italic bool
	Shadow bool // a label's shadow (the sidebar's lines only)
	Click  int  // index into the compiled screen's Hits, -1 for none
}

// Compiled is a screen as the body of a dialog.
type Compiled struct {
	Width int // the body's text width
	Lines [][]DrawRun
	Hits  []DrawHit
	// Missing are textures with no glyph (the game's own pictures).
	Missing []string
}

type uiEmit struct {
	x, row, bottom, dy int
	line               int
	order              int
	text               string
	advance            int
	color              uint32
	bold, italic       bool
	isText             bool
	shadow             bool
	small              int // text size: textSmall is a font delta:us*, textLarge delta:ul*
	minDY              int
	h                  int  // pixels high (0: a line)
	skip               int  // clear rows of the glyph above those (a piece cut from its line's top)
	uni                bool // unifont symbols: the client may give them other widths
	// font: a glyph of a font of its own (a game icon), drawn where its font puts it.
	font string
}

func (e *uiEmit) drawDY() int { return e.dy + uiRow*(e.row-e.line) }

func (e *uiEmit) overlapsY(o *uiEmit) bool {
	t1, t2 := e.row*uiRow+e.dy+e.skip, o.row*uiRow+o.dy+o.skip
	h1, h2 := e.h, o.h
	if h1 <= 0 {
		h1 = uiRow
	}
	if h2 <= 0 {
		h2 = uiRow
	}
	return t1 < t2+h2 && t2 < t1+h1
}

func (e *uiEmit) overlapsX(o *uiEmit) bool {
	r1 := e.x + max(1, e.advance-1)
	r2 := o.x + max(1, o.advance-1)
	return e.x < r2 && o.x < r1
}

// spaces is a cursor move of n pixels in space glyphs.
func spaces(n int) string {
	var sb strings.Builder
	neg := n < 0
	if neg {
		n = -n
	}
	for n >= 512 {
		if neg {
			sb.WriteRune(spaceBase + 16 + 9)
		} else {
			sb.WriteRune(spaceBase + 9)
		}
		n -= 512
	}
	for i := 8; i >= 0; i-- {
		if n&(1<<i) != 0 {
			if neg {
				sb.WriteRune(rune(spaceBase + 16 + i))
			} else {
				sb.WriteRune(rune(spaceBase + i))
			}
		}
	}
	return sb.String()
}

// Compile turns a laid-out screen into dialog lines.
func (a *DrawAtlas) Compile(dl *DrawList) *Compiled {
	c := &Compiled{Width: dl.W, Hits: dl.Hits}
	lines := (dl.H + uiRow - 1) / uiRow
	if lines < 1 {
		lines = 1
	}
	all := a.emits(dl, c)
	for _, e := range all {
		if e.isText && !e.uni && e.bottom > e.row+1 {
			// A large text on three lines is drawn from its middle one, above that line's top: the
			// pictures under it on the third are then a line away, not more than uiMaxDY.
			e.row, e.dy = e.row+1, e.dy-uiRow
		}
		lines = max(lines, e.bottom+1)
	}
	resolveLines(all, lines, uiMaxDY)
	byLine := make([][]*uiEmit, lines)
	for _, e := range all {
		if e.line >= 0 && e.line < lines {
			byLine[e.line] = append(byLine[e.line], e)
		}
	}
	for row := 0; row < lines; row++ {
		es := byLine[row]
		sort.SliceStable(es, func(i, j int) bool { return es[i].order < es[j].order })
		c.Lines = append(c.Lines, a.line(row, dl.W, es, dl.Hits))
	}
	return c
}

// nearPlain draws a picture at the nearest size it has and asks for this one; nil without any.
func (a *DrawAtlas) nearPlain(pi *plainInfo, im DrawImage, order int) []*uiEmit {
	if pi == nil {
		return nil
	}
	es := plainEmits(pi, im, order, a.fine)
	if es != nil {
		a.wantPic(im)
		if im.Tint != 0 {
			for _, e := range es {
				e.color = tintColor(e.color, im.Tint)
			}
		}
	}
	return es
}

// emits are the glyphs of everything a screen draws; pictures without any go to c.Missing.
func (a *DrawAtlas) emits(dl *DrawList, c *Compiled) []*uiEmit {
	var all []*uiEmit
	missing := map[string]bool{}
	pictures := map[[4]int]bool{} // the boxes of the pictures that are no frames
	for _, im := range dl.Images {
		if a.plain[im.Tex] != nil && a.nine[im.Tex] == nil {
			pictures[[4]int{im.X, im.Y, im.W, im.H}] = true
		}
	}
	for order, op := range dl.Ops {
		if op >= 0 {
			im := dl.Images[op]
			if base := unscaled(im.Tex); base != im.Tex && a.nine[im.Tex] == nil && a.plain[im.Tex] == nil {
				a.wantPic(im) // a frame at a scale it was not made at: its full borders this time
				im.Tex = base
			}
			var es []*uiEmit
			pi := a.plain[im.Tex]
			exact := pi != nil && pi.sizes[[2]int{im.W, im.H}] != nil
			_, bound := a.bound[im.Tex]
			box := [4]int{im.X, im.Y, im.W, im.H}
			if ni := a.nine[im.Tex]; ni != nil && !exact {
				if ni.varied {
					a.wantPic(im) // its middle is more than stretched rows: a picture next time
				}
				es = a.nineEmits(ni, im, order, a.fine && pictures[box])
			} else if pi != nil && (exact || !bound) {
				es = plainEmits(pi, im, order, a.fine)
				if !exact || pi.soft[[2]int{im.W, im.H}] || !a.fine && !pi.cutAt(im) {
					a.wantPic(im) // drawn at the nearest size or place it has, or softer: made at this one next time
				}
			}
			if es != nil {
				if im.Tint != 0 {
					for _, e := range es {
						e.color = tintColor(e.color, im.Tint)
					}
				}
				all = append(all, es...)
			} else if e := a.boundEmit(im, order); e != nil {
				all = append(all, e)
			} else if near := a.nearPlain(pi, im, order); near != nil {
				all = append(all, near...) // a bound picture in a box far bigger than its folder's glyphs
			} else if e := a.iconEmit(im, order); e != nil {
				all = append(all, e)
			} else if e := a.packIconEmit(im, order); e != nil {
				a.wantPic(im)
				all = append(all, e) // a picture the screens were not seen to draw: its form icon
			} else if a.wantPic(im); !missing[im.Tex] {
				missing[im.Tex] = true
				c.Missing = append(c.Missing, im.Tex)
			}
			continue
		}
		t := dl.Texts[-1-op]
		all = append(all, textEmits(t, order)...)
	}
	return all
}

func (a *DrawAtlas) nineEmits(ni *nineInfo, im DrawImage, order int, onPicture bool) []*uiEmit {
	var out []*uiEmit
	if im.W < 1 || im.H < 1 || im.Y < 0 {
		return nil
	}
	row0, phase := im.Y/uiRow, im.Y%uiRow
	midW := im.W - ni.l - ni.r
	// Cut at the screen's lines: every piece is a line's glyph drawn from that line's top, clear
	// above the picture where it starts lower, so one font holds them all. The sidebar (fine),
	// whose pictures are cut from their own tops, cuts a frame over or under one of the same box
	// the same way, so the two share a grid: pieces on different grids overlap and send the
	// layers below them up a line each, past what the fonts reach (resolveLines).
	cut, below := phase, 0
	if onPicture {
		cut, below = 0, phase
	}
	for _, band := range bandsOf(ni, im.H, cut) {
		row := row0 + band.row
		caps := ni.caps[nineKey(band)]
		add := func(x int, g glyphRef, col uint32) {
			if g.r == 0 {
				return
			}
			out = append(out, &uiEmit{x: x, row: row, bottom: row + (below+band.dy+len(band.rows)-1)/uiRow, dy: below, skip: band.dy,
				h: len(band.rows), order: order, text: string(g.r), advance: g.advance, color: col})
		}
		if ni.l > 0 {
			add(im.X, caps[0], 0xFFFFFF)
		}
		if midW > 0 {
			// Rows of one colour make one bar.
			for i := 0; i < len(band.rows); {
				c := ni.mid[band.rows[i]]
				j := i + 1
				for j < len(band.rows) && ni.mid[band.rows[j]] == c {
					j++
				}
				if c.A != 0 {
					alpha := a.nearestAlpha(c.A)
					col := uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B)
					x, left := im.X+ni.l, midW
					for lw := 7; lw >= 0 && left > 0; lw-- {
						w := 1 << lw
						for left >= w {
							if g, ok := a.bars[barKey{band.dy + i, j - i, lw, alpha}]; ok {
								add(x, g, col)
							}
							x += w
							left -= w
						}
					}
				}
				i = j
			}
		}
		if ni.r > 0 {
			add(im.X+max(ni.l, im.W-ni.r), caps[1], 0xFFFFFF)
		}
	}
	return out
}

func (a *DrawAtlas) nearestAlpha(v uint8) uint8 {
	best, bd := uint8(255), 1000
	for _, x := range a.alphas {
		d := int(x) - int(v)
		if d < 0 {
			d = -d
		}
		if d < bd {
			best, bd = x, d
		}
	}
	return best
}

func plainEmits(pi *plainInfo, im DrawImage, order int, fine bool) []*uiEmit {
	gs, ok := pi.sizes[[2]int{im.W, im.H}]
	w, h := im.W, im.H
	if !ok {
		// The nearest size there is, centred; one of the same shape first (a keep_ratio
		// picture made at its control's whole rect must not stand in for its fitted size: it
		// would draw stretched over the rect).
		bd := 1 << 30
		for sz, g := range pi.sizes {
			d := abs(sz[0]-im.W) + 2*abs(sz[1]-im.H)
			if im.H > 0 && sz[1] > 0 {
				a, b := float64(sz[0])/float64(sz[1]), float64(im.W)/float64(im.H)
				if math.Abs(a-b) > 0.1*b {
					d += 1 << 20
				}
			}
			if d < bd {
				gs, w, h, bd = g, sz[0], sz[1], d
			}
		}
		if bd == 1<<30 {
			return nil
		}
	}
	// A nearest size is centred where the layout had the picture.
	x, y := im.X, im.Y
	if w != im.W {
		x = centred(im.at[0], im.at[2], im.X, im.W, w)
	}
	if h != im.H {
		y = centred(im.at[1], im.at[3], im.Y, im.H, h)
	}
	if y < 0 {
		return nil
	}
	var out []*uiEmit
	if !fine {
		// Cut at the screen's lines: every piece from its line's top, at the place it was cut for
		// that is nearest.
		ps, at := pi.near(w, h, y)
		top := at % uiRow
		for _, p := range ps {
			row := at/uiRow + p.band
			from, to := max(top, p.band*uiRow), min(top+h, (p.band+1)*uiRow)
			out = append(out, &uiEmit{x: x + p.x, row: row, bottom: row, skip: from - p.band*uiRow, h: to - from, order: order, text: string(p.g.r),
				advance: p.g.advance, color: 0xFFFFFF})
		}
		return out
	}
	for _, p := range gs {
		i, g := p.band, p.g
		row := (y + i*uiRow) / uiRow
		bottom := (y + min(h, (i+1)*uiRow) - 1) / uiRow // a band below a line's top reaches the next
		out = append(out, &uiEmit{x: x + p.x, row: row, bottom: bottom, dy: y % uiRow, h: min(uiRow, h-i*uiRow), order: order, text: string(g.r),
			advance: g.advance, color: 0xFFFFFF})
	}
	return out
}

// centred is where something n pixels long starts to have the middle of the layout's at..at+size,
// which is on the pixels from, from+whole.
func centred(at, size float64, from, whole, n int) int {
	if size <= 0 {
		return from + (whole-n)/2
	}
	return int(math.Floor(at + (size-float64(n))/2 + 0.5))
}

// cutAt reports whether the picture has glyphs cut for im's size at im's place.
func (pi *plainInfo) cutAt(im DrawImage) bool {
	_, ok := pi.sharp[placeKey(im)]
	return ok
}

// near is the picture w x h cut for the place nearest y, and that place; nil without any.
func (pi *plainInfo) near(w, h, y int) (ps []bandPiece, at int) {
	best := 1 << 30
	for d := 0; d < uiRow; d++ {
		cut, ok := pi.sharp[[3]int{w, h, d}]
		if !ok {
			continue
		}
		// The place d below a line's top nearest y: on y's line, the one above or the one below.
		for _, to := range []int{y - y%uiRow + d - uiRow, y - y%uiRow + d, y - y%uiRow + d + uiRow} {
			if to >= 0 && abs(to-y) < best {
				best, ps, at = abs(to-y), cut, to
			}
		}
	}
	return ps, at
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func textEmits(t DrawText, order int) []*uiEmit {
	base := uint32(t.Color[0]*255+0.5)<<16 | uint32(t.Color[1]*255+0.5)<<8 | uint32(t.Color[2]*255+0.5)
	var runs []TextRun
	for _, run := range textRuns(t.Text, base) {
		if t.HUD && run.Color == bedrockColour['7'] {
			run.Color = hudGray
		}
		// Symbols of the unifont are runs of their own: that font cannot be shifted.
		var sb strings.Builder
		uni := false
		flush := func() {
			if sb.Len() > 0 {
				r := run
				r.Text, r.Uni = sb.String(), uni
				runs = append(runs, r)
				sb.Reset()
			}
		}
		for _, r := range run.Text {
			u := uniGlyph(r)
			if !u && !glyphKnown(r) {
				r = '?'
			}
			if u != uni {
				flush()
				uni = u
			}
			sb.WriteRune(r)
		}
		flush()
	}
	total := 0
	for i := range runs {
		runs[i].Width = 0
		for _, r := range runs[i].Text {
			runs[i].Width += runeAdvance(r, runs[i].Bold, uniSize(t.Size, runs[i].Uni))
		}
		total += runs[i].Width
	}
	x := t.X
	switch t.Align {
	case 1:
		x += (t.W - total) / 2
	case 2:
		x += t.W - total
	}
	if t.Y < 0 {
		return nil
	}
	var out []*uiEmit
	tall := 8
	if f := faceOf(t.Size); f != nil && f.ten {
		tall = tenHeight(sizeOf(t.Size))
	} else if sizeOf(t.Size) == textLarge {
		tall = 12 // its lower part is on the next line: kept over what that line draws
	}
	for _, r := range runs {
		e := &uiEmit{x: x, row: t.Y / uiRow, dy: t.Y % uiRow, bottom: (t.Y + tall - 1) / uiRow, h: tall + 1, order: order,
			text: r.Text, advance: r.Width, color: r.Color, bold: r.Bold, italic: r.Italic, isText: true, minDY: -1, small: t.Size, shadow: t.Shadow}
		if r.Uni { // on the nearest line, where the unifont puts it
			e.row = (t.Y + uiRow/2) / uiRow
			e.dy, e.bottom, e.font, e.uni = 0, e.row, UIFont(0), true
		}
		out = append(out, e)
		x += r.Width
	}
	return out
}

// tintColor is c multiplied by the image's color t (both 0xRRGGBB).
func tintColor(c, t uint32) uint32 {
	ch := func(s int) uint32 { return ((c >> s & 0xFF) * (t >> s & 0xFF) / 255) << s }
	return ch(16) | ch(8) | ch(0)
}

// iconEmit stands a game icon (16 x 16, 5 pixels above its line's top) in for a picture of the
// game's own: on the line where it comes nearest to the picture's middle.
func (a *DrawAtlas) iconEmit(im DrawImage, order int) *uiEmit {
	if !a.icons {
		return nil
	}
	font, c, ok := vanillaIcon(iconKey(im.Tex + ".png"))
	if !ok {
		return nil
	}
	adv, ok := gameIconAdvances()[font+string(c)]
	if !ok {
		return nil
	}
	n, _ := strconv.Atoi(strings.TrimPrefix(font, Namespace+":game"))
	idx := n*gameFontSize + int(c-0xE000)
	// The glyph of the box's own size whose top is where the picture's is.
	fit := min(im.W, im.H)
	size := max(min(fit, maxIconBox), 1)
	top := max(0, centred(im.at[1], im.at[3], im.Y, im.H, size))
	line := top / uiRow
	p := top - line*uiRow
	if p+size > 2*uiRow && size >= 16-p {
		line, p = line+1, p-uiRow // from the line below: the glyph stands above it, not over three
	}
	p = max(p, 7-size) // the client refuses an ascent over the height
	if p+size > 2*uiRow {
		// One glyph over more than two lines is painted over by what lies under it on the lines
		// below (Java draws line by line): cut into pieces like the packs' own next time.
		a.wantPic(im)
	}
	want := iconVariant{size, iconCell - 5 - size - p}
	lift, exact := -p, size >= 6 && (a.have[idx][want] || want == (iconVariant{iconCell, 0}))
	if !exact {
		if size >= 6 && a.have != nil {
			a.want(idx, want) // the next conversion makes it
		}
		// Until then the nearest it has: about the box's size, its top nearest the one that
		// centres the picture.
		bestErr := 1 << 30
		try := func(v iconVariant) {
			if v.size > fit+2 || v.size < min(fit, maxIconBox)*2/3 {
				return
			}
			top2 := 2*im.Y + im.H - v.size // twice the top that centres it
			l := max(0, (top2+2*(v.size+v.lift-11)+uiRow)/(2*uiRow))
			e := abs(2*(l*uiRow+11-v.size-v.lift) - top2) // twice the error
			e += 4 * abs(v.size-min(fit, maxIconBox))     // the box's own size before the exact place
			if e < bestErr || e == bestErr && (v.size < size || v.size == size && v.lift+v.size-11 < lift) {
				size, lift, line, bestErr = v.size, v.size+v.lift-11, l, e
			}
		}
		try(iconVariant{iconCell, 0})
		for v := range a.have[idx] {
			try(v)
		}
		for _, k := range plainLifts {
			try(iconVariant{iconCell, k})
		}
		if bestErr == 1<<30 { // a box far from every size: the plain glyph, centred as near as lines go
			var k int
			line, k = plainPlace(im.Y, im.H)
			size, lift = iconCell, iconCell+k-11
		}
	}
	if size != iconCell || lift != iconCell-11 {
		font, c = gameFontAt(idx, iconVariant{size, lift - size + 11})
		adv = uint8(int(0.5+float64(int(adv)-1)*float64(size)/iconCell) + 1) // as the client rounds a scaled glyph
	}
	return &uiEmit{x: centred(im.at[0], im.at[2], im.X, im.W, size), row: line, bottom: line + 1, line: line, dy: -lift, h: size, order: order, text: string(c), advance: int(adv),
		color: 0xFFFFFF, font: font}
}

// resolveLines moves earlier glyphs up to the line of later ones they are under, so the later
// one is drawn over them (the rows a glyph covers are counted from the line it is drawn on, so a
// glyph moved up takes what it reaches below along); maxDY is the lowest a font's glyphs stand below their line.
func resolveLines(all []*uiEmit, lines, maxDY int) {
	whole := maxDY > uiMaxDY
	for _, e := range all {
		e.line = e.row
		if whole && e.h > 0 { // a text's shadow too
			e.bottom = max(e.bottom, (e.row*uiRow+e.dy+e.h-1)/uiRow)
		}
	}
	for pass, changed := 0, true; changed && pass < 2*lines+2; pass++ {
		changed = false
		byRow := make([][]*uiEmit, lines)
		for _, e := range all {
			for r := max(0, e.line); r <= e.bottom && r < lines; r++ {
				byRow[r] = append(byRow[r], e)
			}
		}
		for _, bucket := range byRow {
			sort.SliceStable(bucket, func(i, j int) bool { return bucket[i].order < bucket[j].order })
			for j := 1; j < len(bucket); j++ {
				later := bucket[j]
				for i := 0; i < j; i++ {
					earlier := bucket[i]
					if whole && earlier.line < later.line {
						// The sidebar: Java draws each line as a text of its own and batches
						// them by sheet, not in order, so two glyphs that overlap go on one line,
						// the upper one's, whichever is drawn first.
						earlier, later = later, earlier
					}
					if earlier.font != "" || (!whole && earlier.order >= later.order) || earlier.line <= later.line || !earlier.overlapsX(later) || !earlier.overlapsY(later) {
						if whole {
							earlier, later = bucket[i], bucket[j]
						}
						continue
					}
					if earlier.dy+uiRow*(earlier.row-later.line) > maxDY {
						continue
					}
					earlier.line = later.line
					changed = true
					if whole {
						later = bucket[j]
					}
				}
			}
		}
	}
}

// line builds one line: its click areas, then its glyphs.
func (a *DrawAtlas) line(row, width int, es []*uiEmit, hits []DrawHit) []DrawRun {
	var out []DrawRun
	push := func(r DrawRun) {
		if r.Text == "" {
			return
		}
		if n := len(out); n > 0 {
			p := &out[n-1]
			if p.Font == r.Font && p.Color == r.Color && p.Bold == r.Bold && p.Italic == r.Italic && p.Click == r.Click {
				p.Text += r.Text
				return
			}
		}
		out = append(out, r)
	}
	// A move goes with the run before it when that one is plain, so runs stay few.
	move := func(n int) {
		if n == 0 {
			return
		}
		if k := len(out); k > 0 && !out[k-1].Bold && out[k-1].Click < 0 && strings.HasPrefix(out[k-1].Font, uiFont) {
			out[k-1].Text += spaces(n)
			return
		}
		push(DrawRun{Text: spaces(n), Font: UIFont(0), Color: 0xFFFFFF, Click: -1})
	}
	owner := make([]int, width)
	for i := range owner {
		owner[i] = -1
	}
	// A line's cell goes to the area covering most of the line's height there (a later one on a
	// tie, so what is drawn over wins): an area reaching a few pixels into a line (a button just
	// below a toggle) does not take the clicks of the control the line shows.
	top, bottom := row*uiRow, row*uiRow+uiRow
	cover := make([]int, width)
	for i, h := range hits {
		c := min(bottom, h.Y+h.H) - max(top, h.Y)
		if c <= 0 {
			continue
		}
		for x := max(0, h.X); x < min(width, h.X+h.W); x++ {
			if c >= cover[x] {
				owner[x], cover[x] = i, c
			}
		}
	}
	for start := 0; start < width; {
		end := start
		for end < width && owner[end] == owner[start] {
			end++
		}
		push(DrawRun{Text: spaces(end - start), Font: UIFont(0), Color: 0xFFFFFF, Click: owner[start]})
		start = end
	}
	lineWidth := width + 1
	move(-width)
	cursor := 0
	// Unifont symbols last: a client whose unifont gives one another width then moves only what
	// comes after it on the line, which is nothing.
	sort.SliceStable(es, func(i, j int) bool { return !es[i].uni && es[j].uni })
	for _, e := range es {
		if e.font != "" {
			move(e.x - cursor)
			push(DrawRun{Text: e.text, Font: e.font, Color: e.color, Bold: e.bold, Italic: e.italic, Click: -1})
			cursor = e.x + e.advance
			continue
		}
		move(e.x - cursor)
		dy := e.drawDY()
		if dy < 0 && !e.isText {
			dy = 0
		}
		font := UIFont(min(dy, uiMaxDY))
		switch f := faceOf(e.small); {
		case f != nil && f.ten:
			font = tenFont(e.small, min(dy, uiMaxDY))
		case sizeOf(e.small) == textSmall:
			font = SmallFont(min(dy, uiMaxDY))
		case sizeOf(e.small) == textLarge:
			font = LargeFont(min(dy, uiMaxDY))
		}
		push(DrawRun{Text: e.text, Font: font, Color: e.color, Bold: e.bold, Italic: e.italic, Click: -1})
		cursor = e.x + e.advance
	}
	move(lineWidth - cursor)
	return out
}

// gameIconAdvances is the advance of each game icon glyph, by its font and character.
var gameIconAdvances = sync.OnceValue(func() map[string]uint8 {
	m := map[string]uint8{}
	for i, f := range vanillaIconFiles() {
		font, c := gameFont(i)
		if a, ok := gameIconAdvance[f]; ok {
			m[font+string(c)] = a
		}
	}
	return m
})

// uniSize is the text size a run is measured at: unifont symbols are the client's own size.
func uniSize(ts int, uni bool) int {
	if uni {
		return textNormal
	}
	return ts
}

// packIconEmit draws a pack's picture that has no glyph sheet of its own (one no screen was seen
// to draw, as a form's button may name any) with its glyph in the form icon font, 16 pixels,
// centred in its box as near as the lines go.
func (a *DrawAtlas) packIconEmit(im DrawImage, order int) *uiEmit {
	key := iconKey(im.Tex + ".png")
	c, ok := a.formIcons[key]
	if !ok || !a.icons {
		return nil
	}
	adv := a.formIconAdv[key]
	if adv == 0 {
		adv = iconCell + 1
	}
	line, k := plainPlace(im.Y, im.H)
	return &uiEmit{x: im.X + (im.W-iconCell)/2, row: line, bottom: line + 1, line: line, dy: 11 - iconCell - k, h: iconCell, order: order,
		text: string(c), advance: int(adv), color: 0xFFFFFF, font: plainFont(k)}
}

func (a *DrawAtlas) want(idx int, v iconVariant) {
	files := vanillaIconFiles()
	if idx < 0 || idx >= len(files) {
		return
	}
	a.wantMu.Lock()
	if a.wants == nil {
		a.wants = map[string]bool{}
	}
	a.wants[files[idx]+"|"+strconv.Itoa(v.size)+"|"+strconv.Itoa(v.lift)] = true
	a.wantMu.Unlock()
}

// Wants takes the sizes of the client's own textures that screens drawn since the last call
// wanted and the pack has no glyph of (for Input.IconWants).
func (a *DrawAtlas) Wants() []string {
	a.wantMu.Lock()
	defer a.wantMu.Unlock()
	out := make([]string, 0, len(a.wants))
	for w := range a.wants {
		out = append(out, w)
	}
	a.wants = nil
	sort.Strings(out)
	return out
}

// placeKey is a picture's size and how far below a line's top it starts.
func placeKey(im DrawImage) [3]int { return [3]int{im.W, im.H, max(0, im.Y) % uiRow} }

func (a *DrawAtlas) wantPic(im DrawImage) {
	if im.W <= 0 || im.H <= 0 {
		return
	}
	a.wantMu.Lock()
	if a.picWants == nil {
		a.picWants = map[string]bool{}
	}
	a.picWants[im.Tex+"|"+strconv.Itoa(im.W)+"|"+strconv.Itoa(im.H)+"|"+strconv.Itoa(placeKey(im)[2])] = true
	a.wantMu.Unlock()
}

// PicWants takes the packs' pictures screens drawn since the last call showed without glyphs of
// their size (for Input.PicWants).
func (a *DrawAtlas) PicWants() []string {
	a.wantMu.Lock()
	defer a.wantMu.Unlock()
	out := make([]string, 0, len(a.picWants))
	for w := range a.picWants {
		out = append(out, w)
	}
	a.picWants = nil
	sort.Strings(out)
	return out
}
