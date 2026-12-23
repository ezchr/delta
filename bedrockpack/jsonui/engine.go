package jsonui

import (
	"fmt"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// The control tree and its frame loop, as the game runs a screen:
//   - creation: variables ($x, $x|default, variables blocks with requires), ignored (ancestor
//     variables only), children, then the factory (a control_name template is built with its
//     owner), the collection item;
//   - bindings go to one of three lists: per frame (always, always_when_visible), structural
//     (#collection_length, #maximum_grid_items, grid dimensions) and normal; a bind pass happens
//     only for queued roots; view bindings are listeners; collection indexes are set in the
//     collection pass; factory children are queued for the collection pass only;
//   - a frame: settle loop, per-frame bindings, the template grids create, bind and lay out the
//     items they draw in the same frame.

// PlatformVars are the variables the game sets for every screen on a PC.
var PlatformVars = map[string]any{
	"$desktop_screen": true, "$pocket_screen": false, "$pocket_edition": false, "$win10_edition": true,
	"$is_ps4": false, "$is_xbox": false, "$is_nx": false, "$is_console": false, "$is_holographic": false,
	"$education_edition": false, "$is_pregame": false, "$is_publish": true, "$is_ios": false, "$is_android": false,
	"$is_windows_10_mobile": false, "$is_gear_vr": false, "$is_osx": false, "$touch": false, "$is_ps5": false,
	"$trial": false, "$is_on_3p_server": true, "$build_platform_UWP": false, "$is_editor_mode_enabled": false,
}

var screenGlobals = map[string]any{"#is_container_screen": false, "#bundle_has_selected_item": false,
	"#bundle_tooltip_visible": false, "#gamepad_helper_visible": false, "#is_using_gamepad": false, "#is_touch": false}

var condOf = map[string]int{"none": 0, "once": 1, "always": 2, "always_when_visible": 3, "visible": 4, "visibility_changed": 5}
var btypeOf = map[string]int{"none": 0, "global": 1, "collection": 2, "collection_details": 3, "view": 4}

const viewDepth = 18

const (
	listFrame = iota
	listStruct
	listNormal
)

// Binding is one entry of a control's bindings.
type Binding struct {
	Type, Cond                   int
	Name, Override, Coll         string
	SrcCtrlName, SrcProp, Target string
	srcCtrl                      *Control
	sibling                      bool
	Index                        int
	ranOnce                      bool
	lastVis                      int // -1 unknown
	list                         int
	Raw                          map[string]any
}

func str(m map[string]any, k string) string { s, _ := m[k].(string); return s }

func newBinding(b map[string]any) *Binding {
	t, ok := btypeOf[str(b, "binding_type")]
	if _, has := b["binding_type"]; !has {
		t, ok = 1, true
	}
	if !ok {
		t = 1
	}
	sc := strings.TrimSpace(str(b, "source_control_name"))
	if strings.HasPrefix(sc, "(") && strings.ContainsAny(sc, "'\"") {
		// An expression of $variables (put in as quoted values): its value is the name.
		if r, ok := Eval(sc, func(string) any { return nil }).(string); ok {
			sc = r
		}
	}
	for strings.HasPrefix(sc, "(") && strings.HasSuffix(sc, ")") {
		sc = strings.TrimSpace(sc[1 : len(sc)-1])
	}
	return &Binding{Raw: b, Type: t, Cond: condOf[str(b, "binding_condition")], Name: str(b, "binding_name"),
		Override: str(b, "binding_name_override"), Coll: str(b, "binding_collection_name"), SrcCtrlName: sc,
		sibling: Truthy(b["resolve_sibling_scope"]), SrcProp: str(b, "source_property_name"),
		Target: str(b, "target_property_name"), Index: -1, lastVis: -1}
}

type listener struct {
	c *Control
	b *Binding
}

type factory struct {
	name, cname string
	ids         map[string]any
	template    *Control
	scope       *scope
}

type grid struct {
	dims     *[2]int
	template *Control
	max      int
	hasMax   bool
	items    map[int]*Control
	scope    *scope
	ns       string
	tref     string
	tprops   map[string]any
	rescale  string
}

type scope struct {
	// up is the parent's scope, base the global variables (shared by every scope of a screen and
	// never written); vars what this scope sets on top of them, dflt which of those are defaults
	// (ones a later setting may replace). A scope is not written once a child is made from it.
	up   *scope
	base map[string]any
	vars map[string]any
	dflt map[string]bool
}

func (s *scope) copy() *scope { return &scope{up: s, base: s.base} }

func (s *scope) get(k string) (any, bool) {
	for c := s; c != nil; c = c.up {
		if v, ok := c.vars[k]; ok {
			return v, true
		}
	}
	v, ok := s.base[k]
	return v, ok
}

func (s *scope) val(k string) any { v, _ := s.get(k); return v }

// isDflt reports whether the variable's value is a default.
func (s *scope) isDflt(k string) bool {
	for c := s; c != nil; c = c.up {
		if _, ok := c.vars[k]; ok {
			return c.dflt[k]
		}
	}
	return false
}

// set sets a variable; dflt says it is a default.
func (s *scope) set(n string, v any, dflt bool) {
	if s.vars == nil {
		s.vars, s.dflt = map[string]any{}, map[string]bool{}
	}
	s.vars[n] = v
	if dflt {
		s.dflt[n] = true
	} else {
		delete(s.dflt, n)
	}
}

// flat is every variable of the scope, globals included.
func (s *scope) flat() map[string]any {
	var chain []*scope
	n := len(s.base)
	for c := s; c != nil; c = c.up {
		chain = append(chain, c)
		n += len(c.vars)
	}
	m := make(map[string]any, n)
	for k, v := range s.base {
		m[k] = v
	}
	for i := len(chain) - 1; i >= 0; i-- {
		for k, v := range chain[i].vars {
			m[k] = v
		}
	}
	return m
}

// Var is a variable of the control's scope.
func (c *Control) Var(k string) any {
	if c.scope == nil {
		return nil
	}
	return c.scope.val(k)
}

// Scope is the control's variables, globals included (a map made on first use).
func (c *Control) Scope() map[string]any {
	if c.flatScope == nil && c.scope != nil {
		c.flatScope = c.scope.flat()
	}
	return c.flatScope
}

// Control is one control of a screen.
type Control struct {
	// Set when another renderer laid the control out: the rect its ancestors cut it to (nil: not
	// known, or a scrolling panel cuts it), and a picture's drawn part (Quad: x, y, w, h, u, v, uw,
	// vh, texture w, h; empty but not nil when nothing of it shows).
	Clip *[4]float64
	Quad []float64

	ID          int
	Name, Type  string
	Props       map[string]any
	Parent      *Control
	Children    []*Control
	Bag         map[string]any
	bagChildren map[string]any
	Visible     bool
	EffVisible  bool
	Layer       float64
	Alpha       float64
	// PriorityHidden: hidden by its use_priority stack panel for lack of room (layout only).
	PriorityHidden bool
	Bindings       [3][]*Binding
	ItemIndex      int
	HasItem        bool
	CollName       string
	factory        *factory
	IsTemplate     bool
	IsGridItem     bool
	grid           *grid
	Registered     bool
	Rect           [4]float64 // x, y, w, h in UI units
	listeners      map[string][]listener
	CreatedIn      int
	flatScope      map[string]any
	scope          *scope
	NS             string
	initVisible    bool
	FromFactory    bool
	GridPos        [2]int
	gridIndex      int
	// Ref is the definition the control was built from ("ns.name"), "" for an inline one.
	Ref string

	size           [2]float64
	sizeOK         [2]bool
	spec, min, max *[2][]term
	fill           *fillState
	last           *[2]float64
	ScrollY        float64
	laidOut        bool
}

// Path is the names from the root down, joined by "/".
func (c *Control) Path() string {
	var n []string
	for x := c; x != nil; x = x.Parent {
		n = append(n, x.Name)
	}
	for i, j := 0, len(n)-1; i < j; i, j = i+1, j-1 {
		n[i], n[j] = n[j], n[i]
	}
	return strings.Join(n, "/")
}

// Walk calls f for c and every control below it, in tree order.
func (c *Control) Walk(f func(*Control)) {
	f(c)
	for _, k := range c.Children {
		k.Walk(f)
	}
}

// Get is a property of the control's bag (nil when it has none).
func (c *Control) Get(prop string) any { return c.Bag[prop] }

// Prop is a property of the control's definition, variables put in.
func (c *Control) Prop(k string) any { return c.Props[k] }

// PropStr is a string property.
func (c *Control) PropStr(k string) string { s, _ := c.Props[k].(string); return s }

// Form is a server form packet (ModalFormRequest JSON).
type Form struct {
	Raw      map[string]any
	Type     string
	Buttons  []map[string]any
	Elements []map[string]any
}

// NewForm reads a form packet's JSON object.
func NewForm(f map[string]any) *Form {
	f = normalizeForm(f)
	t := str(f, "type")
	if t == "" {
		t = "form"
	}
	switch t {
	case "action":
		t = "form"
	case "custom":
		t = "custom_form"
	}
	out := &Form{Raw: f, Type: t}
	if bs, ok := f["buttons"].([]any); ok {
		for _, b := range bs {
			m, _ := b.(map[string]any)
			if m == nil {
				m = map[string]any{}
			}
			out.Buttons = append(out.Buttons, m)
		}
	}
	els, ok := f["content"].([]any)
	if !ok {
		els, _ = f["elements"].([]any)
	}
	for _, e := range els {
		if m, ok := e.(map[string]any); ok {
			out.Elements = append(out.Elements, m)
		}
	}
	return out
}

func normalizeForm(f map[string]any) map[string]any {
	o := map[string]any{}
	for k, v := range f {
		o[k] = v
	}
	t, _ := o["type"].(string)
	if t == "" {
		t = "form"
	}
	if _, hasC := o["content"]; !hasC && (t == "form" || t == "action") {
		if b, ok := o["body"]; ok {
			o["content"] = b
		}
	}
	if t == "action" {
		o["type"] = "form"
	}
	var btns []any
	if bs, ok := o["buttons"].([]any); ok {
		for _, b := range bs {
			m, _ := b.(map[string]any)
			nm := map[string]any{}
			for k, v := range m {
				nm[k] = v
			}
			if s, ok := nm["image"].(string); ok {
				nm["image"] = map[string]any{"type": "path", "data": s}
			}
			btns = append(btns, nm)
		}
	}
	o["buttons"] = btns
	if _, ok := o["body"]; !ok {
		s, _ := o["content"].(string)
		o["body"] = s
	}
	return o
}

func (f *Form) Title() string { return Text(f.Raw["title"]) }

func (f *Form) Body() string {
	if v, ok := f.Raw["body"]; ok {
		return Text(v)
	}
	if f.Type != "custom_form" {
		return Text(f.Raw["content"])
	}
	return ""
}

// Data lets the caller answer the game's getters before the form's own values: globals by name,
// collection values by collection, name and index. ok false falls through to the defaults.
type Data struct {
	Global     func(name string) (any, bool)
	Collection func(c *Control, coll, name string, idx int) (any, bool)
	// Grow lets the caller add to a control once it is built (its bag, say).
	Built func(c *Control)
}

// Screen builds and runs one screen. Log collects the content log lines the game would write.
type Screen struct {
	// DeferHidden leaves the children of a hidden control unbound until it is shown (its own
	// bindings, #visible among them, still run; SetVisible queues it when it shows): packs that
	// keep all their form screens in one tree, picked by the title, bind the shown one only.
	DeferHidden      bool
	Defs             *Defs
	Form             *Form
	Size             [2]float64
	Log              []string
	frame            int
	rebindAll        bool
	bindQueue        []*Control
	collectQueue     []*Control
	layoutDirty      bool
	gridSkip         bool
	FormTextGlobal   bool
	Created          int
	Root             *Control
	Layout           *Layout
	focus, focusSeen *Control
	structPending    bool
	ids              int
	Data             Data
	// AllGridItems builds every item of a template grid, not only those its clip shows (a
	// caller that scrolls the screen itself).
	AllGridItems bool
	// Lang is the packs' texts (texts/<lang>.lang) for localized labels.
	Lang map[string]string
}

// NewScreen makes a screen for form at size (UI units).
func NewScreen(d *Defs, form *Form, w, h float64) *Screen {
	return &Screen{Defs: d, Form: form, Size: [2]float64{w, h}, frame: -1, rebindAll: true, layoutDirty: true, gridSkip: true}
}

// Build creates the screen's control tree from ref ("ns.name").
func (s *Screen) Build(ref string) error {
	props := s.Defs.Flat(ref)
	if props == nil {
		return fmt.Errorf("no element %s", ref)
	}
	ns, name, _ := strings.Cut(ref, ".")
	base := make(map[string]any, len(PlatformVars)+len(s.Defs.GlobalVars))
	for k, v := range PlatformVars {
		base[k] = v
	}
	for k, v := range s.Defs.GlobalVars {
		base[k] = v
	}
	sc := &scope{base: base}
	s.Root = s.create(name, props, nil, sc, ns, false, nil, ref)
	if s.Root == nil {
		return fmt.Errorf("%s is ignored", ref)
	}
	s.Root.Walk(s.resolveSourceControls)
	return nil
}

var reVar = regexp.MustCompile(`\$[A-Za-z_]\w*`)

func subst(v any, sc *scope) any {
	switch t := v.(type) {
	case string:
		if strings.HasPrefix(t, "$") {
			key, _, _ := strings.Cut(t, "|")
			if r, ok := sc.get(key); ok {
				return r
			}
			return t
		}
		if strings.HasPrefix(strings.TrimSpace(t), "(") {
			return exprSubst(t, sc)
		}
		if strings.Contains(t, "$") {
			return reVar.ReplaceAllStringFunc(t, func(k string) string {
				if r, ok := sc.get(k); ok {
					return Text(r)
				}
				return k
			})
		}
		return t
	case []any:
		o := make([]any, len(t))
		for i := range t {
			o[i] = subst(t[i], sc)
		}
		return o
	case map[string]any:
		o := make(map[string]any, len(t))
		for k, x := range t {
			o[k] = subst(x, sc)
		}
		return o
	}
	return v
}

// exprSubst puts a $variable's value into an expression as the one value it is (UIEval looks a
// $name token up as a whole value): a string quoted, so an empty or spaced string stays one
// operand ("'a' + $style)" with $style "" is 'a' + ''), a number or bool as its word. Quoted
// parts of the expression are left alone; an unknown $name stays for a later scope.
func exprSubst(t string, sc *scope) string {
	if !strings.Contains(t, "$") {
		return t
	}
	var b strings.Builder
	rs := []rune(t)
	for i := 0; i < len(rs); {
		c := rs[i]
		if c == '\'' || c == '"' {
			j := i + 1
			for j < len(rs) && rs[j] != c {
				j++
			}
			if j < len(rs) {
				j++
			}
			b.WriteString(string(rs[i:j]))
			i = j
			continue
		}
		if c == '$' {
			j := i + 1
			for j < len(rs) && (rs[j] == '_' || unicode.IsLetter(rs[j]) || unicode.IsDigit(rs[j])) {
				j++
			}
			name := string(rs[i:j])
			end := j
			if j < len(rs) && rs[j] == '|' { // $name|default
				k := j + 1
				for k < len(rs) && (rs[k] == '_' || unicode.IsLetter(rs[k]) || unicode.IsDigit(rs[k])) {
					k++
				}
				end = k
			}
			if v, ok := sc.get(name); ok && j > i+1 {
				b.WriteString(exprLiteral(v))
				i = end
				continue
			}
			b.WriteString(string(rs[i:end]))
			i = end
			continue
		}
		b.WriteRune(c)
		i++
	}
	return b.String()
}

// exprLiteral is a value written as one expression operand.
func exprLiteral(v any) string {
	switch t := v.(type) {
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case string:
		if strings.HasPrefix(strings.TrimSpace(t), "(") {
			return t // an expression inside an expression
		}
		if strings.HasPrefix(t, "#") && !strings.ContainsAny(t, " '\"()") {
			return t // a property's name: read as the property ("$name_binding": "#x")
		}
		if !strings.Contains(t, "'") {
			return "'" + t + "'"
		}
		return "\"" + t + "\""
	}
	return Text(v)
}

var reExprish = regexp.MustCompile(`[()=<>+*/]|\bnot\b|\band\b|\bor\b`)

func varExpr(v any, sc *scope) any {
	switch v.(type) {
	case bool, float64:
		return v
	case string:
	default:
		return Truthy(v)
	}
	r := subst(v, sc)
	st, ok := r.(string)
	if !ok {
		return r
	}
	if reExprish.MatchString(st) {
		return Eval(st, func(n string) any {
			if strings.HasPrefix(n, "$") {
				return sc.val(n)
			}
			return nil
		})
	}
	return st
}

func (s *Screen) create(name string, props map[string]any, parent *Control, ps *scope, ns string, template bool, bagExtra map[string]any, ref string) *Control {
	if ig, ok := props["ignored"]; ok {
		v := varExpr(ig, ps)
		switch t := v.(type) {
		case bool:
			if t {
				return nil
			}
		case float64:
			if t != 0 {
				return nil
			}
		}
	}
	sc := ps.copy()
	defaults := map[string]any{}
	for _, k := range sortedKeys(props) {
		v := props[k]
		if !strings.HasPrefix(k, "$") {
			continue
		}
		n, _, _ := strings.Cut(k, "|")
		if strings.HasSuffix(k, "|default") {
			defaults[n] = v
		} else {
			sc.set(n, subst(v, ps), false)
		}
	}
	for _, n := range sortedKeys(defaults) {
		_, inProps := props[n]
		_, inParent := ps.get(n)
		if !inProps && (!inParent || ps.isDflt(n)) {
			sc.set(n, subst(defaults[n], sc), true)
		}
	}
	if vl, ok := props["variables"].([]any); ok {
		for _, e := range vl {
			ent, ok := e.(map[string]any)
			if !ok {
				continue
			}
			apply := true
			if req, has := ent["requires"]; has && req != nil {
				r := varExpr(req, sc)
				if rs, ok := r.(string); ok {
					apply = rs != "" && !strings.HasPrefix(rs, "$")
				} else {
					apply = Truthy(r)
				}
			}
			if !apply {
				continue
			}
			for _, k := range sortedKeys(ent) {
				if !strings.HasPrefix(k, "$") {
					continue
				}
				n, _, _ := strings.Cut(k, "|")
				_, inScope := sc.get(n)
				if !strings.HasSuffix(k, "|default") {
					sc.set(n, subst(ent[k], sc), false)
				} else if !inScope || sc.isDflt(n) {
					sc.set(n, subst(ent[k], sc), true)
				}
			}
		}
	}
	p := make(map[string]any, len(props))
	for k, v := range props {
		if strings.HasPrefix(k, "$") {
			continue
		}
		if k == "controls" || k == "variables" {
			p[k] = v
		} else {
			p[k] = subst(v, sc)
		}
	}
	// A property written as an expression of $variables only ("texture": "('a/' + $kind)") is
	// a value once the definition is resolved; one that reads #properties is left to bindings.
	for k, v := range p {
		if st, ok := v.(string); ok && strings.HasPrefix(strings.TrimSpace(st), "(") && !strings.Contains(st, "#") && !strings.Contains(st, "$") {
			if r := Eval(st, func(string) any { return nil }); r != nil {
				p[k] = r
			}
		}
	}
	ctype, _ := p["type"].(string)
	if ctype == "" {
		ctype = "panel"
	}
	s.ids++
	c := &Control{ID: s.ids, Name: name, Type: ctype, Props: p, Parent: parent, Bag: map[string]any{},
		Visible: true, EffVisible: true, Alpha: 1, ItemIndex: -1, CreatedIn: s.frame, NS: ns,
		IsTemplate: template, Ref: ref}
	c.scope = sc
	rv, isStr := props["visible"].(string)
	if isStr && strings.HasPrefix(rv, "#") {
		c.initVisible = true
	} else if v, has := props["visible"]; has {
		c.initVisible = Truthy(v)
	} else {
		c.initVisible = true
	}
	s.Created++
	if parent != nil {
		parent.Children = append(parent.Children, c)
	}
	if v, has := p["visible"]; has {
		if vs, ok := v.(string); ok && strings.HasPrefix(vs, "#") {
			c.Visible = true
		} else {
			c.Visible = Truthy(v)
		}
	}
	c.Layer = Num(p["layer"])
	if a, ok := p["alpha"].(float64); ok {
		c.Alpha = a
	}
	if pb, ok := p["property_bag"].(map[string]any); ok {
		for k, v := range pb {
			c.Bag[k] = v
		}
	}
	var pb map[string]any
	if parent != nil {
		pb = parent.bagChildren
	}
	for k, v := range pb {
		c.Bag[k] = v
	}
	if pbc, ok := p["property_bag_for_children"].(map[string]any); ok {
		c.bagChildren = map[string]any{}
		for k, v := range pb {
			c.bagChildren[k] = v
		}
		for k, v := range pbc {
			c.bagChildren[k] = v
		}
	} else if len(pb) > 0 {
		c.bagChildren = map[string]any{}
		for k, v := range pb {
			c.bagChildren[k] = v
		}
	}
	if ctype == "toggle" {
		if _, has := c.Bag["#toggle_state"]; !has {
			// A toggle's state is in its own bag from creation; a radio group's toggle is on
			// when its index is the group's default. An unset $variable is no value.
			get := func(k string) any {
				v := p[k]
				if s, ok := v.(string); ok && strings.HasPrefix(s, "$") {
					return nil
				}
				return v
			}
			on := Truthy(get("toggle_default_state"))
			if Truthy(get("radio_toggle_group")) && get("toggle_group_default_selected") != nil {
				on = int(Num(get("toggle_group_forced_index"))) == int(Num(get("toggle_group_default_selected")))
			}
			c.Bag["#toggle_state"] = on
		}
	}
	for k, v := range bagExtra {
		c.Bag[k] = v
	}
	if ctype != "factory" {
		if bl, ok := p["bindings"].([]any); ok {
			for _, b := range bl {
				if bm, ok := b.(map[string]any); ok {
					s.addBinding(c, newBinding(bm))
				}
			}
		}
	}
	if ctype == "stack_panel" || ctype == "collection_panel" || ctype == "grid" {
		c.CollName, _ = p["collection_name"].(string)
	}
	if s.Data.Built != nil {
		s.Data.Built(c)
	}
	// children
	ctrls := props["controls"]
	if cs, ok := ctrls.(string); ok && strings.HasPrefix(cs, "$") {
		k, _, _ := strings.Cut(cs, "|")
		ctrls = sc.val(k)
	}
	if cl, ok := ctrls.([]any); ok {
		for _, e := range cl {
			ent, ok := e.(map[string]any)
			if !ok {
				continue
			}
			for _, k := range sortedKeys(ent) {
				v := ent[k]
				cn, base, _ := SplitKey(k)
				if strings.HasPrefix(cn, "$") {
					kk, _, _ := strings.Cut(cn, "|")
					if nv, ok := sc.val(kk).(string); ok {
						cn = nv
					}
				}
				if strings.HasPrefix(base, "$") {
					kk, _, _ := strings.Cut(base, "|")
					bv, ok := sc.val(kk).(string)
					if !ok {
						continue
					}
					base = strings.TrimLeft(bv, "@")
					k = cn + "@" + base
				}
				vm, _ := v.(map[string]any)
				cp := s.Defs.Instance(k, vm, ns)
				cref := ""
				if base != "" {
					cref = base
					if !strings.Contains(cref, ".") {
						cref = ns + "." + cref
					}
				}
				s.create(cn, cp, c, sc, ns, template, nil, cref)
			}
		}
	}
	if ctype == "grid" {
		s.initGrid(c, sc, ns)
	}
	f, _ := p["factory"].(map[string]any)
	if ctype == "factory" {
		f = map[string]any{"name": name, "control_ids": p["control_ids"], "control_name": p["control_name"]}
	}
	if f != nil {
		ids, _ := f["control_ids"].(map[string]any)
		c.factory = &factory{name: str(f, "name"), ids: ids, cname: str(f, "control_name"), scope: sc}
		if cname := str(f, "control_name"); cname != "" {
			r := strings.TrimLeft(cname, "@")
			if !strings.Contains(r, ".") {
				r = ns + "." + r
			}
			if tp := s.Defs.Flat(r); tp != nil {
				holder := &Control{Name: "<template>", Type: "panel", Bag: map[string]any{}}
				rns, rname, _ := strings.Cut(r, ".")
				parts := strings.Split(rname, ".")
				tn, _, _ := SplitKey(parts[len(parts)-1])
				if t := s.create(tn, tp, holder, sc, rns, true, nil, r); t != nil {
					t.Parent = nil
					c.factory.template = t
				}
			}
		}
	}
	if parent != nil && (parent.Type == "stack_panel" || parent.Type == "collection_panel") && parent.CollName != "" &&
		!Truthy(p["ignoreCollectionItem"]) {
		c.HasItem = true
		c.ItemIndex = -1
		if ci, ok := p["collection_index"]; ok && ci != nil {
			c.ItemIndex = int(Num(ci))
		}
	}
	return c
}

func (s *Screen) addBinding(c *Control, b *Binding) {
	switch {
	case (b.Type == 1 || b.Type == 2) && (b.Cond == 2 || b.Cond == 3):
		b.list = listFrame
	case (b.Type == 1 || b.Type == 2) && structural(c, b):
		b.list = listStruct
	default:
		b.list = listNormal
	}
	c.Bindings[b.list] = append(c.Bindings[b.list], b)
}

func structural(c *Control, b *Binding) bool {
	t := b.Override
	if t == "" {
		t = b.Name
	}
	switch {
	case t == "#collection_length" && (c.Type == "stack_panel" || c.Type == "collection_panel"):
		return true
	case t == "#maximum_grid_items" && c.Type == "grid":
		return true
	case c.Type == "grid" && t != "" && t == c.PropStr("grid_dimension_binding"):
		return true
	}
	return false
}

func (s *Screen) resolveSourceControls(c *Control) {
	for _, l := range c.Bindings {
		for _, b := range l {
			if b.SrcCtrlName != "" && b.srcCtrl == nil {
				var start *Control
				if b.sibling && c.Parent != nil {
					start = c.Parent
				}
				b.srcCtrl = s.FindBFS(b.SrcCtrlName, start)
			}
		}
	}
}

// FindBFS finds a control by name breadth first from start (the root when nil).
func (s *Screen) FindBFS(name string, start *Control) *Control {
	if start == nil {
		start = s.Root
	}
	q := []*Control{start}
	for len(q) > 0 {
		n := q[0]
		q = q[1:]
		if n.Name == name {
			return n
		}
		q = append(q, n.Children...)
	}
	return nil
}

// ---- grids

func (s *Screen) initGrid(c *Control, sc *scope, ns string) {
	p := c.Props
	g := &grid{items: map[int]*Control{}, scope: sc, ns: ns, rescale: str(p, "grid_rescaling_type")}
	if d, ok := p["grid_dimensions"].([]any); ok && len(d) == 2 {
		g.dims = &[2]int{int(Num(d[0])), int(Num(d[1]))}
	}
	if mi, ok := p["maximum_grid_items"]; ok && mi != nil {
		g.max, g.hasMax = int(Num(mi)), true
	}
	c.grid = g
	if t := str(p, "grid_item_template"); t != "" {
		ref := strings.TrimLeft(t, "@")
		if !strings.Contains(ref, ".") {
			ref = ns + "." + ref
		}
		if tp := s.Defs.Flat(ref); tp != nil {
			holder := &Control{Name: "<template>", Type: "panel", Bag: map[string]any{}}
			rns, rname, _ := strings.Cut(ref, ".")
			parts := strings.Split(rname, ".")
			tn, _, _ := SplitKey(parts[len(parts)-1])
			if tc := s.create(tn, tp, holder, sc, rns, true, nil, ref); tc != nil {
				tc.Parent = nil
				g.template, g.tref, g.tprops = tc, ref, tp
			}
		}
	}
}

// CollectionLen is the length of a collection.
func (s *Screen) CollectionLen(name string) int {
	if s.Data.Global != nil {
		if v, ok := s.Data.Global("\x00len:" + name); ok {
			return int(Num(v))
		}
	}
	if name == "form_buttons" || name == "" {
		return len(s.Form.Buttons)
	}
	return 0
}

func (s *Screen) gridShape(c *Control, itemW, gridW float64) (cols, rows, n int) {
	g := c.grid
	if g.dims != nil {
		cols, rows = g.dims[0], g.dims[1]
		n = cols * rows
		if g.hasMax && g.max < n {
			n = g.max
		}
		return max(1, cols), rows, max(0, n)
	}
	if c.CollName != "" {
		n = s.CollectionLen(c.CollName)
	}
	if g.hasMax && g.max < n {
		n = g.max
	}
	if g.rescale == "vertical" {
		return max(1, n), 1, n
	}
	cols = 1
	if itemW > 0 && gridW > 0 {
		cols = max(1, int(gridW/itemW+1e-6))
	}
	return cols, (n + cols - 1) / cols, n
}

func (s *Screen) gridCreateItems(c *Control, clip *[4]float64) []*Control {
	g := c.grid
	if g.tref == "" {
		return nil
	}
	var made []*Control
	x, y, w := c.Rect[0], c.Rect[1], c.Rect[2]
	var isz *[2]float64
	var first *Control
	for _, k := range sortedInts(g.items) {
		first = g.items[k]
		break
	}
	if first != nil && first.sizeOK[0] {
		isz = &[2]float64{first.size[0], first.size[1]}
	} else if s.Layout != nil {
		isz = s.Layout.templateSize(c)
	}
	iw := 0.0
	if isz != nil {
		iw = isz[0]
	}
	cols, _, n := s.gridShape(c, iw, w)
	rns, rname, _ := strings.Cut(g.tref, ".")
	parts := strings.Split(rname, ".")
	tn, _, _ := SplitKey(parts[len(parts)-1])
	for i := 0; i < n; i++ {
		if _, ok := g.items[i]; ok {
			continue
		}
		col, row := i%cols, i/cols
		if clip != nil && isz != nil {
			ix, iy := x+float64(col)*isz[0], y+float64(row)*isz[1]
			if ix >= clip[2] || iy >= clip[3] || ix+isz[0] <= clip[0] || iy+isz[1] <= clip[1] {
				continue
			}
		}
		it := s.create(tn+strconv.Itoa(i), g.tprops, c, g.scope, rns, false, nil, g.tref)
		if it == nil {
			continue
		}
		it.IsGridItem = true
		if c.CollName != "" {
			it.HasItem, it.ItemIndex = true, i
		} else {
			it.HasItem = false
		}
		it.GridPos = [2]int{col, row}
		it.gridIndex = i
		g.items[i] = it
		it.Walk(s.resolveSourceControls)
		made = append(made, it)
	}
	return made
}

func sortedInts(m map[int]*Control) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}

// ---- factories

func (s *Screen) factoryCreate(fc *Control, id string, bag map[string]any, vars map[string]any) *Control {
	f := fc.factory
	ref, _ := f.ids[id].(string)
	if ref == "" && f.cname != "" {
		ref = f.cname
	}
	if ref == "" {
		return nil
	}
	ref = strings.TrimLeft(ref, "@")
	name := id
	if n, r, ok := strings.Cut(ref, "@"); ok && r != "" {
		// "name@ns.control": the control made under that name.
		name, ref = n, r
	}
	if !strings.Contains(ref, ".") {
		ref = fc.NS + "." + ref
	}
	props := s.Defs.Flat(ref)
	if props == nil {
		s.Log = append(s.Log, "[UI][error]-factory: no control "+ref)
		return nil
	}
	sc := f.scope.copy()
	for k, v := range vars {
		sc.set(k, v, sc.isDflt(k))
	}
	rns, _, _ := strings.Cut(ref, ".")
	child := s.create(name, props, fc, sc, rns, false, bag, ref)
	if child == nil {
		return nil
	}
	child.Walk(s.resolveSourceControls)
	s.collectQueue = append(s.collectQueue, child)
	s.layoutDirty = true
	return child
}

func removeChild(p, k *Control) {
	for i, x := range p.Children {
		if x == k {
			p.Children = append(p.Children[:i:i], p.Children[i+1:]...)
			return
		}
	}
}

func (s *Screen) factoryResize(fc *Control, value any) {
	f := fc.factory
	if f == nil {
		return
	}
	var kids []*Control
	for _, ch := range fc.Children {
		if ch.FromFactory {
			kids = append(kids, ch)
		}
	}
	if l, ok := value.([]any); ok {
		want := make([]string, len(l))
		for i, v := range l {
			want[i] = Text(v)
		}
		same := len(kids) == len(want)
		for i := 0; same && i < len(kids); i++ {
			same = kids[i].Name == want[i]
		}
		if same {
			return
		}
		for _, k := range kids {
			removeChild(fc, k)
		}
		for i, cid := range want {
			if ch := s.factoryCreate(fc, cid, nil, nil); ch != nil {
				ch.FromFactory = true
				if fc.CollName != "" && (!ch.HasItem || ch.ItemIndex < 0) {
					ch.HasItem, ch.ItemIndex = true, i
				}
			}
		}
		s.structPending = true
		return
	}
	n := int(Num(value))
	if !fc.EffVisible {
		n = 0
	}
	if n > 1000 {
		n = 1000
	}
	if len(kids) == n {
		return
	}
	if n < len(kids) {
		for _, k := range kids[n:] {
			removeChild(fc, k)
		}
	}
	for i := len(kids); i < n; i++ {
		if ch := s.factoryCreate(fc, f.cname, nil, nil); ch != nil {
			ch.FromFactory = true
			if ch.Name == "" {
				ch.Name = "item"
			}
			ch.Name += strconv.Itoa(i)
			if fc.CollName != "" {
				ch.HasItem, ch.ItemIndex = true, i
			}
		}
	}
	s.structPending = true
}

// RequestFactory is a controller's request to a named factory: its children replaced by the
// control of id, with bag in every control of the new subtree; the whole tree binds again.
func (s *Screen) RequestFactory(fname, cid string, bag map[string]any, vars map[string]any) []*Control {
	var hits []*Control
	s.Root.Walk(func(c *Control) {
		if c.factory != nil && (c.factory.name == fname || c.Name == fname) {
			hits = append(hits, c)
		}
	})
	for _, fc := range hits {
		for _, k := range append([]*Control{}, fc.Children...) {
			if k.FromFactory {
				removeChild(fc, k)
			}
		}
		if ch := s.factoryCreate(fc, cid, bag, vars); ch != nil {
			ch.FromFactory = true
			ch.Walk(func(c *Control) {
				for k, v := range bag {
					c.Bag[k] = v
				}
			})
		}
	}
	s.rebindAll = true
	return hits
}

// ---- data

func (s *Screen) globalGet(name string) (any, bool) {
	if s.Data.Global != nil {
		if v, ok := s.Data.Global(name); ok {
			return v, true
		}
	}
	f := s.Form
	switch name {
	case "#title_text":
		return f.Title(), true
	case "#form_text":
		if s.FormTextGlobal {
			return f.Body(), true
		}
	case "#form_button_length":
		return float64(len(f.Buttons)), true
	case "#form_button_contents":
		l := make([]any, len(f.Buttons))
		for i, b := range f.Buttons {
			t := str(b, "type")
			if t == "" {
				t = "button"
			}
			l[i] = t
		}
		return l, true
	case "#custom_form_length":
		l := make([]any, len(f.Elements))
		for i, e := range f.Elements {
			t := str(e, "type")
			if t == "" {
				t = "label"
			}
			l[i] = t
		}
		return l, true
	case "#close_button_visible":
		return f.Type != "modal", true
	case "#submit_text":
		if t := str(f.Raw, "submit"); t != "" {
			return t, true
		}
		return "gui.submit", true
	case "#submit_button_visible":
		return f.Type == "custom_form", true
	case "#server_icon", "#server_outline_icon":
		return "", true
	}
	if v, ok := screenGlobals[name]; ok {
		return v, true
	}
	if strings.HasPrefix(name, "#safezone_") {
		return false, true
	}
	return nil, false
}

func numF(v any, d float64) float64 {
	if v == nil {
		return d
	}
	f := Num(v)
	if f == 0 && !Truthy(v) {
		return d
	}
	return f
}

func fmtG(f float64) string { return strconv.FormatFloat(f, 'g', 6, 64) }

// CustomElementValue is a custom form element's collection getter at the element's defaults.
func CustomElementValue(e map[string]any, name string) (any, bool) {
	t := str(e, "type")
	text := Text(e["text"])
	switch name {
	case "#custom_text", "#custom_multiselect_text":
		return text, true
	case "#custom_tooltip_text":
		return Text(e["tooltip"]), true
	case "#custom_toggle_state":
		return t == "toggle" && Truthy(e["default"]), true
	case "#custom_dropdown", "#custom_multiselect":
		return false, true
	case "#custom_toggle_enabled", "#custom_slider_enabled", "#custom_input_enabled":
		return true, true
	}
	lo, hi := numF(e["min"], 0), numF(e["max"], 1)
	step := numF(e["step"], 1)
	val := 0.0
	if t == "slider" {
		if d, ok := e["default"]; ok {
			val = Num(d)
		} else {
			val = lo
		}
	}
	switch name {
	case "#custom_slider_text":
		return text + ": " + fmtG(val), true
	case "#custom_slider_text_value":
		return fmtG(val), true
	case "#custom_slider_value":
		if hi > lo {
			return (val - lo) / (hi - lo), true
		}
		return 0.0, true
	case "#custom_slider_steps":
		if t == "step_slider" {
			st, _ := e["steps"].([]any)
			return float64(len(st)), true
		}
		if step > 0 {
			return float64(int((hi-lo)/step+0.5)) + 1, true
		}
		return 1.0, true
	case "#custom_slider_timeout":
		return 0.0, true
	}
	if t == "step_slider" {
		steps, _ := e["steps"].([]any)
		i := int(Num(e["default"]))
		in := i >= 0 && i < len(steps)
		switch name {
		case "#custom_slider_step_text":
			if in {
				return text + ": " + Text(steps[i]), true
			}
			return text + ": ", true
		case "#custom_slider_step_text_value":
			if in {
				return Text(steps[i]), true
			}
			return "", true
		case "#custom_slider_step_value":
			if len(steps) > 1 {
				return float64(i) / float64(len(steps)-1), true
			}
			return 0.0, true
		}
	}
	switch name {
	case "#custom_dropdown_length":
		o, _ := e["options"].([]any)
		return float64(len(o)), true
	case "#dropdown_option_text":
		o, _ := e["options"].([]any)
		i := int(Num(e["default"]))
		if i >= 0 && i < len(o) {
			return Text(o[i]), true
		}
		return "", true
	case "#custom_placeholder_text":
		return Text(e["placeholder"]), true
	case "#custom_input_text":
		return Text(e["default"]), true
	}
	return nil, false
}

func (s *Screen) collectionGet(c *Control, coll, name string, idx int) (any, bool) {
	if s.Data.Collection != nil {
		if v, ok := s.Data.Collection(c, coll, name, idx); ok {
			return v, true
		}
	}
	f := s.Form
	if coll == "form_buttons" || coll == "custom_form" || coll == "" {
		var b map[string]any
		if idx >= 0 && idx < len(f.Buttons) {
			b = f.Buttons[idx]
		}
		switch name {
		case "#form_button_text":
			if b == nil {
				return "", true
			}
			return Text(b["text"]), true
		case "#form_button_texture":
			if b == nil {
				return "", true
			}
			switch img := b["image"].(type) {
			case string:
				return img, true
			case map[string]any:
				if str(img, "type") == "url" {
					return "loading", true
				}
				return Text(img["data"]), true
			}
			return "", true
		case "#form_button_texture_file_system":
			if b != nil {
				switch b["image"].(type) {
				case string, map[string]any:
					return "InUserPackage", true
				}
			}
			return "", true
		}
	}
	if coll == "custom_form" || coll == "" {
		if idx < 0 || idx >= len(f.Elements) {
			return nil, false
		}
		return CustomElementValue(f.Elements[idx], name)
	}
	return nil, false
}

// ---- bag writes and view listeners

func sameValue(a, b any) bool {
	return reflect.TypeOf(a) == reflect.TypeOf(b) && reflect.DeepEqual(a, b)
}

// Write sets a property in a control's bag and tells its listeners.
func (s *Screen) Write(c *Control, prop string, value any) { s.write(c, prop, value, 0) }

func (s *Screen) write(c *Control, prop string, value any, depth int) {
	old := c.Bag[prop]
	c.Bag[prop] = value
	s.applyTarget(c, prop, value)
	if depth > viewDepth {
		s.logOnce("[UI][error]-JSON UI binding loop detected: View bindings on property '" + prop + "' form a cycle")
		return
	}
	if sameValue(old, value) {
		return
	}
	for _, l := range append([]listener{}, c.listeners[prop]...) {
		s.evalView(l.c, l.b, depth+1)
	}
}

func (s *Screen) applyTarget(c *Control, prop string, value any) {
	switch {
	case prop == "#visible":
		s.SetVisible(c, Truthy(value))
	case prop == "#collection_length" && c.factory != nil:
		s.factoryResize(c, value)
	case prop == "#maximum_grid_items" && c.grid != nil:
		c.grid.max, c.grid.hasMax = int(Num(value)), true
		s.layoutDirty = true
	case prop == "#alpha":
		c.Alpha = Num(value)
	case prop == "#text" || prop == "#texture" || prop == "#size_binding_x" || prop == "#size_binding_y":
		s.layoutDirty = true
	}
}

// SetVisible shows or hides a control; a real change queues it for the collection pass and a
// bind (not for templates).
func (s *Screen) SetVisible(c *Control, v bool) {
	if c.Visible == v {
		return
	}
	c.Visible = v
	s.layoutDirty = true
	if v && s.Layout != nil {
		s.Layout.shown(c)
	}
	if !c.IsTemplate {
		s.collectQueue = append(s.collectQueue, c)
		s.bindQueue = append(s.bindQueue, c)
	}
}

func (s *Screen) logOnce(line string) {
	n := len(s.Log)
	for i := max(0, n-3); i < n; i++ {
		if s.Log[i] == line {
			return
		}
	}
	s.Log = append(s.Log, line)
}

func (s *Screen) evalView(c *Control, b *Binding, depth int) {
	src := c
	if b.SrcCtrlName != "" {
		src = b.srcCtrl
	}
	if src == nil {
		return
	}
	val := Eval(b.SrcProp, src.Get)
	if b.Target != "" {
		s.write(c, b.Target, val, depth)
	}
}

func (s *Screen) registerView(c *Control, b *Binding) {
	src := c
	if b.SrcCtrlName != "" {
		src = b.srcCtrl
	}
	if src == nil {
		return
	}
	if src.listeners == nil {
		src.listeners = map[string][]listener{}
	}
	for _, n := range NamesIn(b.SrcProp) {
		src.listeners[n] = append(src.listeners[n], listener{c, b})
		if v := src.Bag[n]; v != nil {
			s.evalView(c, b, 0)
		}
	}
}

func getter(name string, get func(string) (any, bool)) (any, bool) {
	if !strings.HasPrefix(name, "(") {
		return get(name)
	}
	found, any1 := false, false
	v := Eval(name, func(n string) any {
		any1 = true
		x, ok := get(n)
		if ok {
			found = true
			return x
		}
		return nil
	})
	return v, found || !any1
}

func (s *Screen) bind(c *Control, which int, vis bool) {
	for _, b := range append([]*Binding{}, c.Bindings[which]...) {
		if (b.Cond == 3 || b.Cond == 4) && !vis {
			continue
		}
		if b.Cond == 1 {
			if b.ranOnce || (b.Type == 2 && b.Index < 0) {
				continue
			}
			b.ranOnce = true
		}
		if b.Cond == 5 {
			vi := 0
			if vis {
				vi = 1
			}
			if b.lastVis == vi {
				continue
			}
			b.lastVis = vi
		}
		target := b.Override
		if target == "" {
			target = b.Name
		}
		switch {
		case b.Type == 1 && b.Name != "":
			if v, ok := getter(b.Name, s.globalGet); ok {
				s.write(c, target, v, -1)
			}
		case b.Type == 2 && b.Name != "":
			if b.Index < 0 {
				continue
			}
			if v, ok := getter(b.Name, func(n string) (any, bool) { return s.collectionGet(c, b.Coll, n, b.Index) }); ok {
				s.write(c, target, v, -1)
			}
		case b.Type == 4 && !b.ranOnce:
			b.ranOnce = true
			s.registerView(c, b)
		}
	}
}

// ---- collection pass

func findCollectionIndex(c *Control) int {
	for n := c; n != nil; n = n.Parent {
		if n.HasItem {
			return n.ItemIndex
		}
	}
	return 0
}

func (s *Screen) collect(root *Control) {
	s.walkLive(root, func(c *Control) {
		p := c.Parent
		c.EffVisible = c.Visible && (p == nil || p.EffVisible)
		idx := findCollectionIndex(c)
		for _, l := range c.Bindings {
			for _, b := range l {
				if b.Type == 2 || b.Type == 3 {
					b.Index = idx
				}
			}
		}
		if c.HasItem {
			for _, b := range c.Bindings[listNormal] {
				if b.Type == 3 {
					c.Bag["#collection_index"] = float64(c.ItemIndex)
				}
			}
		}
		c.Registered = true
	})
	// A factory sizes itself from its bag's #collection_length in this pass, whether a binding
	// wrote it or the definition's property_bag set it (a count or a list of control ids).
	s.walkLive(root, func(c *Control) {
		if c.factory != nil && !c.IsTemplate {
			if v, ok := c.Bag["#collection_length"]; ok {
				s.factoryResize(c, v)
			}
		}
	})
}

func (s *Screen) walkLive(c *Control, f func(*Control)) {
	f(c)
	for _, k := range append([]*Control{}, c.Children...) {
		s.walkLive(k, f)
	}
}

func (s *Screen) bindData() {
	if s.rebindAll {
		s.bindQueue = []*Control{s.Root}
		s.rebindAll = false
	}
	roots := s.bindQueue
	s.bindQueue = nil
	var live []*Control
	for _, r := range s.outer(roots) {
		if s.attached(r) {
			live = append(live, r)
		}
	}
	s.structPending = false
	for _, r := range live {
		s.walkBind(r, listStruct)
	}
	if s.structPending || len(s.collectQueue) > 0 {
		s.bindQueue = append(live, s.bindQueue...)
		return
	}
	for _, r := range live {
		s.walkBind(r, listNormal)
	}
}

func (s *Screen) outer(roots []*Control) []*Control {
	seen := map[*Control]bool{}
	var uniq []*Control
	for _, r := range roots {
		if !seen[r] {
			seen[r] = true
			uniq = append(uniq, r)
		}
	}
	if len(uniq) < 2 {
		return uniq
	}
	var out []*Control
	for _, r := range uniq {
		n := r.Parent
		for n != nil && !seen[n] && !(n.IsGridItem && s.gridSkip) {
			n = n.Parent
		}
		if n == nil || (n.IsGridItem && s.gridSkip) {
			out = append(out, r)
		}
	}
	return out
}

func (s *Screen) attached(c *Control) bool {
	for c.Parent != nil {
		in := false
		for _, k := range c.Parent.Children {
			if k == c {
				in = true
				break
			}
		}
		if !in {
			return false
		}
		c = c.Parent
	}
	return c == s.Root
}

func (s *Screen) walkBind(c *Control, which int) {
	s.bind(c, which, c.EffVisible)
	if which == listStruct && (s.structPending || len(s.collectQueue) > 0) {
		return
	}
	if s.DeferHidden && !c.Visible && c != s.Root {
		return
	}
	if c.IsGridItem && s.gridSkip {
		return
	}
	for _, k := range append([]*Control{}, c.Children...) {
		s.walkBind(k, which)
	}
}

func (s *Screen) dirty() bool { return s.rebindAll || len(s.bindQueue) > 0 || len(s.collectQueue) > 0 }

func (s *Screen) settle() {
	for guard := 0; s.dirty() && guard < 50; guard++ {
		cq := s.collectQueue
		s.collectQueue = nil
		for _, r := range cq {
			if s.attached(r) {
				s.collect(r)
			}
		}
		s.bindData()
		s.layoutDirty = true
	}
	if s.layoutDirty {
		s.Layout.Solve(s)
		s.layoutDirty = false
	}
}

// OpenForm does what the form screen's controller does on open: a modal form's popup, the
// form's control from server_form_factory by its type.
func (s *Screen) OpenForm() {
	if s.Form.Type == "modal" {
		f := s.Form.Raw
		bag := map[string]any{"#modal_title_text": s.Form.Title(), "#modal_label_text": s.Form.Body(),
			"#modal_left_button_text": Text(f["button1"]), "#modal_rightcancel_button_text": Text(f["button2"])}
		s.RequestFactory("popup_dialog_factory", "modal_dialog_popup", bag, map[string]any{"$two_buttons_visible": true})
	}
	fid := map[string]string{"form": "long_form", "custom_form": "custom_form"}[s.Form.Type]
	if fid != "" {
		bag := map[string]any{"name": "popup_dialog", "#title_text": s.Form.Title(), "#form_text": s.Form.Body()}
		s.RequestFactory("server_form_factory", fid, bag, nil)
	}
	s.collectQueue = append([]*Control{s.Root}, s.collectQueue...)
}

// Open queues the whole tree for its first collection pass (a screen with no form).
func (s *Screen) Open() { s.collectQueue = append([]*Control{s.Root}, s.collectQueue...) }

// RenderFrame runs one frame.
func (s *Screen) RenderFrame() {
	s.frame++
	s.settle()
	var frame func(c *Control)
	frame = func(c *Control) {
		if c.Registered && len(c.Bindings[listFrame]) > 0 {
			s.bind(c, listFrame, c.EffVisible)
		}
		if s.DeferHidden && !c.Visible && c != s.Root {
			return
		}
		for _, k := range c.Children {
			frame(k)
		}
	}
	frame(s.Root)
	var made []*Control
	s.visibleWalkClip(s.Root, nil, func(c *Control, clip *[4]float64) {
		if c.grid != nil && c.grid.tref != "" {
			if s.AllGridItems {
				clip = nil
			}
			made = append(made, s.gridCreateItems(c, clip)...)
		}
	})
	if len(made) > 0 {
		for _, it := range made {
			s.collect(it)
			s.bindQueue = append(s.bindQueue, it)
		}
		s.gridSkip = false
		s.settle()
		s.gridSkip = true
	}
	if s.layoutDirty {
		s.Layout.Solve(s)
		s.layoutDirty = false
	}
	s.updateFocus()
	if s.focus != s.focusSeen {
		s.focusSeen = s.focus
		s.rebindAll = true
	}
}

var focusable = map[string]bool{"button": true, "toggle": true, "dropdown": true, "slider": true, "edit_box": true}

func (s *Screen) updateFocus() {
	var items []*Control
	s.walkLive(s.Root, func(c *Control) {
		if focusable[c.Type] && !c.IsTemplate && c.Registered && c.EffVisible && !strings.Contains(c.Path(), "_tooltip") &&
			Truthy(c.Props["focus_enabled"]) {
			items = append(items, c)
		}
	})
	if len(items) == 0 {
		return
	}
	for _, it := range items {
		if it == s.focus {
			return
		}
	}
	if s.focus == nil {
		createdVisible := func(c *Control) bool {
			for c != nil && c.initVisible {
				c = c.Parent
			}
			return c == nil
		}
		best := items[0]
		bp, bv := Num(best.Props["default_focus_precedence"]), createdVisible(best)
		for _, c := range items[1:] {
			p, v := Num(c.Props["default_focus_precedence"]), createdVisible(c)
			if p > bp || (p == bp && v && !bv) {
				best, bp, bv = c, p, v
			}
		}
		s.focus = best
		return
	}
	x, y := s.focus.Rect[0], s.focus.Rect[1]
	best := items[0]
	bd := (best.Rect[0]-x)*(best.Rect[0]-x) + (best.Rect[1]-y)*(best.Rect[1]-y)
	for _, c := range items[1:] {
		d := (c.Rect[0]-x)*(c.Rect[0]-x) + (c.Rect[1]-y)*(c.Rect[1]-y)
		if d < bd {
			best, bd = c, d
		}
	}
	s.focus = best
}

// InputEvent is a focus change, hover or game event: the whole tree binds again next frame.
func (s *Screen) InputEvent() { s.rebindAll = true }

func (s *Screen) visibleWalkClip(c *Control, clip *[4]float64, f func(*Control, *[4]float64)) {
	if !c.Visible {
		return
	}
	f(c, clip)
	if Truthy(c.Props["clips_children"]) {
		x, y, w, h := c.Rect[0], c.Rect[1], c.Rect[2], c.Rect[3]
		r := [4]float64{x, y, x + w, y + h}
		if clip != nil {
			r = [4]float64{max(clip[0], r[0]), max(clip[1], r[1]), min(clip[2], r[2]), min(clip[3], r[3])}
		}
		clip = &r
	}
	for _, k := range c.Children {
		s.visibleWalkClip(k, clip, f)
	}
}

// Dirty reports whether the screen has binds or collection passes waiting.
func (s *Screen) Dirty() bool { return s.dirty() }

// Run runs frames until the screen settles (at most frames).
func (s *Screen) Run(frames int) {
	var last string
	stable := 0
	for i := 0; i < frames; i++ {
		s.RenderFrame()
		sig := s.signature()
		if sig == last && !s.dirty() {
			stable++
		}
		last = sig
		if i >= 1 && stable >= 1 {
			break
		}
	}
}

func (s *Screen) signature() string {
	var b strings.Builder
	s.Root.Walk(func(c *Control) {
		fmt.Fprintf(&b, "%d %t %.2f %.2f %.2f %.2f\n", c.ID, c.Visible, c.Rect[0], c.Rect[1], c.Rect[2], c.Rect[3])
	})
	return b.String()
}

// EffAlpha is the alpha a control is drawn with: its own alpha times its parent's, clamped to
// [0, 1] (ScreenRenderBatch::_populateRenderControlsCollection multiplies down the tree whatever
// propagate_alpha says, and writes the clamped product into every renderer of the control).
func EffAlpha(c *Control) float64 {
	a := 1.0
	for p := c; p != nil; p = p.Parent {
		a *= p.Alpha
	}
	return math.Max(0, math.Min(1, a))
}

// Enabled is whether a control is enabled: its own enabled (default true, _populateControl), a
// bound #enabled replacing it (UIControl::setEnabled from the bound-property applier), and a
// disabled ancestor disabling it (UIControl::addChild takes the parent's lock state).
func Enabled(c *Control) bool {
	for p := c; p != nil; p = p.Parent {
		if v, ok := p.Bag["#enabled"]; ok {
			if !Truthy(v) {
				return false
			}
			continue
		}
		if v, ok := p.Props["enabled"]; ok && v != nil && !Truthy(v) {
			return false
		}
	}
	return true
}

// IsFactory reports whether the control is the factory of that name.
func (c *Control) IsFactory(name string) bool {
	return c.factory != nil && (c.factory.name == name || c.Name == name)
}
