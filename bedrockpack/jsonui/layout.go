package jsonui

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Layout: size rules per control and axis, solved as a rule set. A size is a number (px),
// "fill", "default", or terms with %, %c, %cm, %sm, %x, %y and px joined by + and -. Hidden
// controls measure 0 and their children are not laid out. Each rule is solved once its inputs
// are known; rules left when nothing more can be solved are reported as the game does and keep
// the size of the last solve (0 for a new control).

const (
	kPx = iota
	kPct
	kPctC
	kPctCM
	kPctSM
	kPctX
	kPctY
	kFill
	kDefault
)

type term struct {
	kind int
	v    float64
}

var reTerm = regexp.MustCompile(`^\s*([+-]?)\s*(-?\d*\.?\d+)\s*(%cm|%sm|%c|%x|%y|%|px)?`)

func parseAxis(v any) []term {
	switch t := v.(type) {
	case nil:
		return nil
	case bool:
		return []term{{kPx, 0}}
	case float64:
		return []term{{kPx, t}}
	case string:
		s := strings.TrimSpace(t)
		if s == "fill" {
			return []term{{kFill, 1}}
		}
		if s == "default" {
			return []term{{kDefault, 1}}
		}
		var out []term
		for pos := 0; pos < len(s); {
			m := reTerm.FindStringSubmatchIndex(s[pos:])
			if m == nil || m[1] == 0 {
				break
			}
			sign := 1.0
			if s[pos+m[2]:pos+m[3]] == "-" {
				sign = -1
			}
			val, _ := strconv.ParseFloat(s[pos+m[4]:pos+m[5]], 64)
			val *= sign
			if m[6] < 0 {
				// ui::parseLayoutAxis: a number with no % or px is dropped ("Dangling number
				// (no %% or px in Size)"), it adds no term.
				pos += m[1]
				continue
			}
			suf := s[pos+m[6] : pos+m[7]]
			k := map[string]int{"%": kPct, "%c": kPctC, "%cm": kPctCM, "%sm": kPctSM, "%x": kPctX, "%y": kPctY, "px": kPx}[suf]
			if k != kPx {
				val /= 100
			}
			out = append(out, term{k, val})
			pos += m[1]
		}
		if len(out) == 0 {
			// No term: the axis keeps type 0, the same as "default" (ui::parseLayoutAxis).
			return []term{{kDefault, 1}}
		}
		return out
	}
	return []term{{kPx, 0}}
}

func hasKind(ts []term, k int) bool {
	for _, t := range ts {
		if t.kind == k {
			return true
		}
	}
	return false
}

var anchors = map[string][2]float64{"top_left": {0, 0}, "top_middle": {0.5, 0}, "top_right": {1, 0},
	"left_middle": {0, 0.5}, "center": {0.5, 0.5}, "right_middle": {1, 0.5}, "bottom_left": {0, 1},
	"bottom_middle": {0.5, 1}, "bottom_right": {1, 1}}

// Anchor is an anchor's point as fractions of the size.
func Anchor(s string) [2]float64 {
	if a, ok := anchors[s]; ok {
		return a
	}
	return [2]float64{0.5, 0.5}
}

// Textures gives a texture's size in pixels (for default_size_scales_to_ratio).
type Textures interface {
	Size(path string) (w, h int, ok bool)
}

type fillState struct {
	key    string
	hasKey bool
	weight float64
}

// Layout solves a screen's sizes and places its controls.
type Layout struct {
	Fonts    Fonts
	Textures Textures
	Errors   []string
	screen   *Screen
	// Place is called after a control is placed (the caller's own positioning, e.g. scrolling).
	Placed func(c *Control)
}

func (l *Layout) spec(c *Control) *[2][]term {
	if c.spec == nil {
		sz, ok := c.Props["size"].([]any)
		if !ok || len(sz) != 2 {
			sz = []any{"default", "default"}
		}
		c.spec = &[2][]term{parseAxis(sz[0]), parseAxis(sz[1])}
		c.min, c.max = nil, nil
		if mn, ok := c.Props["min_size"].([]any); ok && len(mn) == 2 {
			c.min = &[2][]term{parseAxis(mn[0]), parseAxis(mn[1])}
		}
		if mx, ok := c.Props["max_size"].([]any); ok && len(mx) == 2 {
			c.max = &[2][]term{parseAxis(mx[0]), parseAxis(mx[1])}
		}
	}
	return c.spec
}

func liveChildren(c *Control) []*Control {
	var out []*Control
	for _, k := range c.Children {
		if k.Visible {
			out = append(out, k)
		}
	}
	return out
}

func stackAxis(c *Control) int {
	if c != nil && c.Type == "stack_panel" {
		if o, _ := c.Props["orientation"].(string); o == "horizontal" {
			return 0
		}
		return 1
	}
	return -1
}

type rule struct {
	c  *Control
	ax int
}

// Solve sizes and places every control of the screen.
func (l *Layout) Solve(s *Screen) {
	l.screen = s
	root := s.Root
	var order []*Control
	var collect func(c *Control)
	collect = func(c *Control) {
		order = append(order, c)
		c.laidOut = true
		c.sizeOK = [2]bool{}
		c.spec = nil
		if c.Visible || c == root {
			for _, k := range c.Children {
				collect(k)
			}
		}
	}
	collect(root)
	for _, c := range order {
		if !c.Visible && c != root {
			c.size, c.sizeOK = [2]float64{}, [2]bool{true, true}
		}
	}
	root.size, root.sizeOK = s.Size, [2]bool{true, true}
	var rules []rule
	for _, c := range order {
		for ax := 0; ax < 2; ax++ {
			if !c.sizeOK[ax] {
				rules = append(rules, rule{c, ax})
			}
		}
	}
	for progress := true; len(rules) > 0 && progress; {
		progress = false
		var left []rule
		for _, r := range rules {
			if v, ok := l.evalSize(r.c, r.ax, false); ok {
				r.c.size[r.ax], r.c.sizeOK[r.ax] = v, true
				progress = true
			} else {
				left = append(left, r)
			}
		}
		rules = left
	}
	if len(rules) > 0 {
		var names []string
		for i, r := range rules {
			if i < 5 {
				names = append(names, "'"+r.c.Name+"'")
			}
		}
		msg := "[UI][error]-JSON UI unsolvable layout rule set for controls: " + strings.Join(names, ", ")
		if len(rules) > 5 {
			msg += ", ..."
		}
		l.Errors = append(l.Errors, msg)
		s.Log = append(s.Log, msg)
		for _, r := range rules {
			v := 0.0
			if r.c.last != nil {
				v = r.c.last[r.ax]
			}
			r.c.size[r.ax], r.c.sizeOK[r.ax] = v, true
		}
	}
	for _, c := range order {
		sz := c.size
		c.last = &sz
	}
	l.place(root, 0, 0)
	for _, c := range order {
		if c.Type == "scroll_view" && c.Visible {
			l.scrollBox(c)
		} else if c.Type == "slider" && c.Visible {
			l.slider(c)
		}
	}
}

func findIn(c *Control, name string) *Control {
	var hit *Control
	c.Walk(func(n *Control) {
		if hit == nil && n.Name == name {
			hit = n
		}
	})
	return hit
}

func (l *Layout) slider(sl *Control) {
	v := math.Max(0, math.Min(1, Num(sl.Bag["#slider_value"])))
	ax := 0
	if sl.PropStr("slider_direction") == "vertical" {
		ax = 1
	}
	sl.Walk(func(n *Control) {
		switch {
		case n.Name == sl.PropStr("slider_box_control"):
			r := n.Rect
			r[ax] = sl.Rect[ax] + v*sl.Rect[2+ax] - r[2+ax]/2
			l.place(n, r[0], r[1])
		case n.Name == sl.PropStr("progress_control") || n.Name == sl.PropStr("progress_hover_control"):
			n.Bag["#clip_ratio"] = 1 - v
		}
	})
}

func (l *Layout) scrollBox(sv *Control) {
	find := func(k string) *Control {
		name := sv.PropStr(k)
		return findIn(sv, name)
	}
	port, content := find("scroll_view_port"), find("scroll_content")
	track, box := find("scrollbar_track"), find("scrollbar_box")
	if port != nil && content != nil && !Truthy(sv.Props["scrollbar_always_visible"]) {
		bar := find("scroll_box_and_track_panel")
		if bar != nil && bar.Visible != (content.Rect[3] > port.Rect[3]+0.01) {
			l.screen.SetVisible(bar, !bar.Visible)
		}
	}
	if port == nil || content == nil || track == nil || box == nil || !box.Visible || !box.laidOut {
		return
	}
	ch, vh, th := content.Rect[3], port.Rect[3], track.Rect[3]
	if ch <= 0 {
		return
	}
	bh := math.Ceil(th*math.Max(0.1, math.Min(1, vh/ch)) - 1e-4)
	box.size[1] = bh
	box.Walk(func(n *Control) { n.spec = nil })
	l.resizeSubtree(box)
	l.place(box, box.Rect[0], track.Rect[1])
}

func (l *Layout) resizeSubtree(c *Control) {
	for _, k := range liveChildren(c) {
		for ax := 0; ax < 2; ax++ {
			v, _ := l.evalSize(k, ax, true)
			k.size[ax], k.sizeOK[ax] = v, true
		}
		l.resizeSubtree(k)
	}
}

func (l *Layout) evalSize(c *Control, ax int, fallback bool) (float64, bool) {
	sp := l.spec(c)[ax]
	v, ok := l.evalTerms(c, ax, sp, fallback)
	if !ok {
		return 0, false
	}
	// min_size beats max_size; a fill axis keeps max_size but not min_size
	if c.max != nil {
		lv, ok := l.evalTerms(c, ax, c.max[ax], fallback)
		if !ok {
			return 0, false
		}
		v = math.Min(v, lv)
	}
	if c.min != nil && !l.isFill(c, ax) {
		lv, ok := l.evalTerms(c, ax, c.min[ax], fallback)
		if !ok {
			return 0, false
		}
		v = math.Max(v, lv)
	}
	if ax == 0 && c.Parent != nil && Truthy(c.Props["inherit_max_sibling_width"]) {
		// as wide as the widest visible sibling; a sibling that inherits too counts with its
		// own size rule
		for _, s := range c.Parent.Children {
			if s == c || !s.Visible {
				continue
			}
			var sv float64
			var sok bool
			if Truthy(s.Props["inherit_max_sibling_width"]) {
				sv, sok = l.evalTerms(s, 0, l.spec(s)[0], fallback)
			} else {
				sv, sok = s.size[0], s.sizeOK[0]
				if !sok && fallback {
					sv, sok = 0, true
				}
			}
			if !sok {
				return 0, false
			}
			v = math.Max(v, sv)
		}
	}
	return v, true
}

func (l *Layout) parentSize(c *Control, ax int, fallback bool) (float64, bool) {
	p := c.Parent
	if p == nil {
		return l.screen.Size[ax], true
	}
	if !p.sizeOK[ax] {
		if fallback {
			return 0, true
		}
		return 0, false
	}
	return p.size[ax], true
}

func (l *Layout) evalTerms(c *Control, ax int, terms []term, fallback bool) (float64, bool) {
	total := 0.0
	for _, t := range terms {
		switch t.kind {
		case kPx:
			total += t.v
		case kPct:
			ps, ok := l.parentSize(c, ax, fallback)
			if !ok {
				return 0, false
			}
			total += t.v * ps
		case kPctX, kPctY:
			o := 0
			if t.kind == kPctY {
				o = 1
			}
			if !c.sizeOK[o] && !fallback {
				return 0, false
			}
			v := 0.0
			if c.sizeOK[o] {
				v = c.size[o]
			}
			total += t.v * v
		case kPctC, kPctCM:
			cv, ok := l.childrenSize(c, ax, t.kind == kPctCM, fallback)
			if !ok {
				return 0, false
			}
			total += t.v * cv
		case kPctSM:
			m, any1 := math.Inf(-1), false
			if p := c.Parent; p != nil {
				for _, s := range p.Children {
					if s == c || !s.Visible {
						continue
					}
					v := s.size[ax]
					if !s.sizeOK[ax] {
						if !fallback {
							return 0, false
						}
						v = 0
					}
					m, any1 = math.Max(m, v), true
				}
			}
			if !any1 {
				m = 0
			}
			total += t.v * m
		case kFill:
			v, ok := l.fillSize(c, ax, fallback)
			if !ok {
				return 0, false
			}
			total += t.v * v
		case kDefault:
			v, ok := l.defaultSize(c, ax, fallback)
			if !ok {
				return 0, false
			}
			total += v
		}
	}
	return total, true
}

func (l *Layout) childrenSize(c *Control, ax int, maxOnly, fallback bool) (float64, bool) {
	if c.grid != nil {
		return l.gridSize(c, ax, fallback)
	}
	kids := liveChildren(c)
	if len(kids) == 0 {
		return 0, true
	}
	sum, mx := 0.0, math.Inf(-1)
	for _, k := range kids {
		v := k.size[ax]
		if !k.sizeOK[ax] {
			if !fallback {
				return 0, false
			}
			v = 0
		}
		sum += v
		mx = math.Max(mx, v)
	}
	if stackAxis(c) == ax && !maxOnly {
		return sum, true
	}
	return mx, true
}

func (l *Layout) isFill(c *Control, ax int) bool { return hasKind(l.spec(c)[ax], kFill) }

func (l *Layout) fillWeight(c *Control, ax int) float64 {
	n := 0
	for _, s := range c.Parent.Children {
		if s != c && s.Visible && l.isFill(s, ax) {
			n++
		}
	}
	return 1 / float64(1+n)
}

// shown: a control shown solves its size at once; its fill siblings keep theirs, so fills shown
// one by one get the leftover / 1, / 2, / 3 ...
func (l *Layout) shown(c *Control) {
	p := c.Parent
	if p == nil {
		return
	}
	if ax := stackAxis(p); ax >= 0 && l.isFill(c, ax) {
		c.fill = &fillState{weight: l.fillWeight(c, ax)}
	}
}

// Resized solves every rule again as after a window resize: fills split evenly.
func (l *Layout) Resized() {
	l.screen.Root.Walk(func(c *Control) { c.fill = nil })
}

func (l *Layout) fillSize(c *Control, ax int, fallback bool) (float64, bool) {
	p := c.Parent
	if p == nil || stackAxis(p) != ax {
		return 0, true
	}
	ps, ok := l.parentSize(c, ax, fallback)
	if !ok {
		return 0, false
	}
	var key strings.Builder
	key.WriteString(strconv.FormatFloat(ps, 'g', -1, 64))
	used := 0.0
	for _, s := range liveChildren(p) {
		if s == c || l.isFill(s, ax) {
			continue
		}
		v := s.size[ax]
		if !s.sizeOK[ax] {
			if !fallback {
				return 0, false
			}
			v = 0
		}
		key.WriteString("|" + strconv.Itoa(s.ID) + ":" + strconv.FormatFloat(v, 'g', -1, 64))
		used += v
	}
	k := key.String()
	old := c.fill
	if old == nil || (old.hasKey && old.key != k) {
		old = &fillState{weight: l.fillWeight(c, ax)}
	}
	c.fill = &fillState{key: k, hasKey: true, weight: old.weight}
	return (ps - used) * old.weight, true
}

func (l *Layout) defaultSize(c *Control, ax int, fallback bool) (float64, bool) {
	s := l.screen
	if c.Type == "label" {
		if ax == 1 && !c.sizeOK[0] && !fallback {
			return 0, false
		}
		lines, uni, sc, pad := s.LabelLines(c)
		if ax == 0 {
			f := l.Fonts.of(c)
			w := 0.0
			for _, ln := range lines {
				w = math.Max(w, math.Ceil(Width(f, ln, uni)*sc-1e-6))
			}
			return w, true
		}
		return float64(len(lines)) * (l.Fonts.lineH() + pad) * sc, true
	}
	if c.Type == "image" && Truthy(c.Props["default_size_scales_to_ratio"]) && l.Textures != nil {
		if tw, th, ok := l.Textures.Size(TexturePath(c)); ok && tw > 0 && th > 0 {
			ts := [2]float64{float64(tw), float64(th)}
			if hasKind(l.spec(c)[1-ax], kDefault) {
				return ts[ax], true
			}
			if !c.sizeOK[1-ax] {
				if fallback {
					return 0, true
				}
				return 0, false
			}
			return c.size[1-ax] * ts[ax] / ts[1-ax], true
		}
	}
	if c.grid != nil && c.grid.tref != "" {
		return l.gridSize(c, ax, fallback)
	}
	if stackAxis(c) == ax {
		return l.childrenSize(c, ax, false, fallback)
	}
	return l.parentSize(c, ax, fallback)
}

func (l *Layout) templateSize(c *Control) *[2]float64 {
	w, okw := l.gridItemSize(c, 0, true)
	h, okh := l.gridItemSize(c, 1, true)
	if okw && okh && w != 0 && h != 0 {
		return &[2]float64{w, h}
	}
	return nil
}

func (l *Layout) gridItemSize(c *Control, ax int, fallback bool) (float64, bool) {
	g := c.grid
	for _, k := range sortedInts(g.items) {
		if it := g.items[k]; it.sizeOK[ax] {
			return it.size[ax], true
		}
		break
	}
	t := g.template
	if t == nil {
		return 0, true
	}
	v := 0.0
	for _, tm := range l.spec(t)[ax] {
		switch tm.kind {
		case kPx:
			v += tm.v
		case kPct:
			if !c.sizeOK[ax] {
				if fallback {
					return 0, true
				}
				return 0, false
			}
			v += tm.v * c.size[ax]
		default:
			if fallback {
				return 0, true
			}
			return 0, false
		}
	}
	return v, true
}

func (l *Layout) gridSize(c *Control, ax int, fallback bool) (float64, bool) {
	if ax == 1 && !c.sizeOK[0] && !fallback && c.grid.dims == nil {
		return 0, false // the rows follow the columns, which follow the grid's width
	}
	it, ok := l.gridItemSize(c, ax, fallback)
	if !ok {
		return 0, false
	}
	iw, _ := l.gridItemSize(c, 0, true)
	gw := 0.0
	if ax == 1 && c.sizeOK[0] {
		gw = c.size[0]
	}
	cols, rows, _ := l.screen.gridShape(c, iw, gw)
	if ax == 0 {
		return it * float64(cols), true
	}
	return it * float64(rows), true
}

func (l *Layout) place(c *Control, x, y float64) {
	c.Rect = [4]float64{x, y, c.size[0], c.size[1]}
	sa := stackAxis(c)
	cursor := 0.0
	kids := liveChildren(c)
	if sa >= 0 && Truthy(c.Props["use_priority"]) {
		kids = priorityFit(c, kids, sa)
	}
	for _, k := range kids {
		kw, kh := k.size[0], k.size[1]
		af, at := Anchor(k.PropStr("anchor_from")), Anchor(k.PropStr("anchor_to"))
		ox, oy := l.off(k, 0, c), l.off(k, 1, c)
		px := x + af[0]*c.Rect[2] - at[0]*kw + ox
		py := y + af[1]*c.Rect[3] - at[1]*kh + oy
		if c.grid != nil && k.IsGridItem {
			// The cell from the item's index and the columns the laid-out width holds (the
			// items may have been made before the grid had its width).
			col, row := k.GridPos[0], k.GridPos[1]
			if cols, _, _ := l.screen.gridShape(c, kw, c.size[0]); cols > 0 && kw > 0 && c.grid.dims == nil {
				col, row = k.gridIndex%cols, k.gridIndex/cols
			}
			px, py = x+float64(col)*kw, y+float64(row)*kh
			if cols, _, _ := l.screen.gridShape(c, kw, c.size[0]); c.grid.rescale == "horizontal" && c.grid.dims == nil {
				// The width the columns leave over is on both sides alike (measured on the
				// client: 3 columns of 100 in a grid of 325 start 12.5 in).
				px += math.Max(0, c.size[0]-float64(cols)*kw) / 2
			}
		} else if sa >= 0 {
			// stack children follow each other; anchors and offset are not read, except with
			// use_child_anchors: against the parent across, against the child's own size along
			ua := Truthy(c.Props["use_child_anchors"])
			fx, fy := 0.0, 0.0
			if ua {
				fx, fy = af[0]-at[0], af[1]-at[1]
			}
			if sa == 0 {
				px = x + cursor + fx*kw
				py = y
				if ua {
					py = y + af[1]*c.Rect[3] - at[1]*kh
				}
				cursor += kw
			} else {
				py = y + cursor + fy*kh
				px = x
				if ua {
					px = x + af[0]*c.Rect[2] - at[0]*kw
				}
				cursor += kh
			}
		}
		l.place(k, px, py)
	}
	if l.Placed != nil {
		l.Placed(c)
	}
}

// priorityFit is a use_priority stack panel's overflow rule (LayoutRuleTerm::compute, the
// stack term): when the visible children's sizes along the axis add up to more than the panel's
// own size, the children are walked by their layout priority, lowest first (a stable sort), and
// one with a priority above 0 that does not fit in what is left is hidden, its parent's bag
// getting "<name>_invisible" = true; children at priority 0 or below always stay. The rest keep
// their order.
func priorityFit(c *Control, kids []*Control, ax int) []*Control {
	own := c.size[ax]
	sum := 0.0
	for _, k := range kids {
		k.PriorityHidden = false
		sum += k.size[ax]
	}
	for _, k := range kids {
		delete(c.Bag, k.Name+"_invisible")
	}
	if own <= 0 || sum <= own {
		return kids
	}
	order := append([]*Control{}, kids...)
	sort.SliceStable(order, func(i, j int) bool { return Num(order[i].Props["priority"]) < Num(order[j].Props["priority"]) })
	left := own
	for _, k := range order {
		if Num(k.Props["priority"]) > 0 && k.size[ax] > left {
			k.PriorityHidden = true
			c.Bag[k.Name+"_invisible"] = true
			continue
		}
		left -= k.size[ax]
	}
	out := kids[:0:0]
	for _, k := range kids {
		if !k.PriorityHidden {
			out = append(out, k)
		}
	}
	return out
}

// Move shifts a control and everything below it.
func Move(c *Control, dx, dy float64) {
	c.Walk(func(n *Control) { n.Rect[0] += dx; n.Rect[1] += dy })
}

// off is a control's offset on one axis. LayoutRule::addAxisOffsetTerms builds offsets with the
// same terms as sizes (setRelativeLayoutRule passes the control and its parent alike for both):
// % is of the parent's size on that axis, %x / %y of the control's own width / height, %c / %cm
// of its children, %sm of its largest sibling.
func (l *Layout) off(k *Control, ax int, parent *Control) float64 {
	ol, ok := k.Props["offset"].([]any)
	if !ok || len(ol) != 2 {
		return 0
	}
	t := 0.0
	for _, tm := range parseAxis(ol[ax]) {
		switch tm.kind {
		case kPx:
			t += tm.v
		case kPct:
			t += tm.v * parent.size[ax]
		case kPctX, kPctY, kPctC, kPctCM, kPctSM:
			v, _ := l.evalTerms(k, ax, []term{tm}, true)
			t += v
		}
	}
	return t
}

// GUIScale is the game's GUI scale for a window on a PC (offset -1, as players' options hold).
func GUIScale(w, h int) int {
	s := min(w/376, h/250)
	base := 0
	if s >= 2 {
		base = min(s-1, 7)
	}
	lo := int(math.Ceil(float64(base+1)/2)) - (base + 1)
	return max(0, min(7, base+max(lo, min(0, -1)))) + 1
}

// UIUnits is a window's size in UI units at scale s.
func UIUnits(w, h, s int) (float64, float64) {
	return math.Ceil(float64(w) / float64(s)), math.Ceil(float64(h) / float64(s))
}
