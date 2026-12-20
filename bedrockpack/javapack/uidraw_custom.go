package javapack

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Drawn custom forms: a custom form's screen (the packs' custom_form, often the game's own
// element controls inside a frame of the pack's) laid out with the form's elements in their
// order, each by the control the form's factory makes for its type, and their values now. Every
// control a player changes is a click area (HitElement): a toggle flips, a slider has an area
// per step, a dropdown opens its option list (an option picks), a text box asks for its text.
// The bridge keeps the values, draws the screen again after each change and sends the whole
// answer on submit (core/bridge/forms_drawn.go).

// FormElementIn is a custom form's element and its value now.
type FormElementIn struct {
	// Type is label, header, divider, toggle, slider, step_slider, dropdown, input or
	// multiselect.
	Type        string
	Text        string
	Placeholder string
	Tooltip     string
	// Options are a dropdown's or multiselect's options, a step slider's steps.
	Options        []string
	Min, Max, Step float64

	On       bool    // toggle
	Value    float64 // slider
	Index    int     // dropdown, step slider
	Input    string  // input
	Selected []bool  // multiselect, by option
}

// SliderSteps is how many values a slider or step slider has.
func (e *FormElementIn) SliderSteps() int {
	if e.Type == "step_slider" {
		return max(1, len(e.Options))
	}
	if e.Max <= e.Min {
		return 1
	}
	return int(min(100000, math.Floor((e.Max-e.Min)/e.step()+1e-9))) + 1
}

func (e *FormElementIn) step() float64 {
	if e.Step > 0 {
		return e.Step
	}
	return 1
}

// SliderIndex is the step a slider or step slider is at.
func (e *FormElementIn) SliderIndex() int {
	n := e.SliderSteps()
	i := e.Index
	if e.Type != "step_slider" {
		i = int(math.Round((e.Value - e.Min) / e.step()))
	}
	return max(0, min(n-1, i))
}

// StepValue is a slider's value at step i.
func (e *FormElementIn) StepValue(i int) float64 {
	return min(e.Max, max(e.Min, e.Min+float64(i)*e.step()))
}

// valueText is a slider's value as the client writes it beside the label.
func (e *FormElementIn) valueText() string {
	if e.Type == "step_slider" {
		if i := e.SliderIndex(); i < len(e.Options) {
			return e.Options[i]
		}
		return ""
	}
	v := e.StepValue(e.SliderIndex())
	return strconv.FormatFloat(math.Round(v*1e4)/1e4, 'f', -1, 64)
}

func (b *uiBuild) customGlobals() {
	sub := b.data.Submit
	if sub == "" {
		sub = "Submit"
	}
	b.globals["#custom_form_length"] = strconv.Itoa(len(b.data.Custom))
	b.globals["#submit_text"] = sub
	b.globals["#submit_button_visible"] = "true"
	b.globals["#not_data_bound"] = "true" // a control without an enabled binding is enabled
}

// isFormControl reports whether full is the control the form screen's factory makes for a
// form (not the screen's content around it).
func (lib *uiLib) isFormControl(full string) bool {
	return full != lib.formContent()
}

// element is the custom form element being built, nil outside one.
func (b *uiBuild) element() *FormElementIn { return b.elemAt(b.elem) }

func (b *uiBuild) elemAt(i int) *FormElementIn {
	if i < 0 || i >= len(b.data.Custom) {
		return nil
	}
	return &b.data.Custom[i]
}

// customFactory makes the custom form's elements: each by the control the factory names for
// its type (control_ids), in the form's order.
func (b *uiBuild) customFactory(n *uiInst, ids map[string]any, key string, depth int) {
	for i := range b.data.Custom {
		if i >= 200 {
			break
		}
		ref, _ := ids[b.data.Custom[i].Type].(string)
		ref = strings.TrimPrefix(ref, "@")
		if ref == "" {
			continue // a type the screen has no control for: not shown, as on Bedrock
		}
		cd, miss := b.lib.resolved(b.lib.fullName("", ref), 0)
		if cd == nil || miss != "" {
			b.miss("control " + ref)
			continue
		}
		old := b.elem
		b.elem = i
		c := b.from(ref, b.gameDef(ref), func() *uiInst { return b.inst(ref, key+"/"+strconv.Itoa(i), cd, n.vs(), i, depth+1) })
		b.elem = old
		if c != nil {
			n.kids = append(n.kids, c)
		}
	}
}

// skipGameForm reports whether the game's own form control ref is left out of the screen: for
// a custom form its custom_form is drawn when the game's pack has it, its controls being known.
func (b *uiBuild) skipGameForm(ref string) bool {
	if !b.lib.isGameForm(ref) {
		return false
	}
	full := b.lib.norm(ref)
	return b.data.Custom == nil || full != "server_form.custom_form" || b.lib.defs[full] == nil
}

// elemToggle is the state of a toggle that belongs to a custom form's element (by the
// collection it is bound to), and sets what a click on it does.
func (b *uiBuild) elemToggle(n *uiInst) (bool, bool) {
	e := b.element()
	if e == nil {
		return false, false
	}
	grid, _ := subst(n.vs()["$toggle_grid_collection_name"], n.vs(), 0).(string)
	switch grid {
	case "custom_form":
		n.elem = b.elem
		switch e.Type {
		case "toggle":
			n.act = "toggle"
			return e.On, true
		case "dropdown", "multiselect":
			n.act = "open"
			return b.data.Open == b.elem+1, true
		}
	case "custom_dropdown":
		n.elem, n.act, n.actVal = b.elem, "pick", n.coll
		return e.Index == n.coll, true
	case "custom_multiselect":
		n.elem, n.act, n.actVal = b.elem, "multi", n.coll
		return n.coll >= 0 && n.coll < len(e.Selected) && e.Selected[n.coll], true
	}
	return false, false
}

// customCollection is what the custom form's collections give a control: the element's values
// (custom_form), its dropdown's or multiselect's options; nil for another collection.
func (b *uiBuild) customCollection(name string, n *uiInst) map[string]string {
	if b.data.Side != nil {
		return b.data.Side.collection(name, n.coll)
	}
	e := b.element()
	if e == nil {
		return nil
	}
	switch name {
	case "custom_form":
		steps := e.SliderSteps()
		frac := 0.0
		if steps > 1 {
			frac = float64(e.SliderIndex()) / float64(steps-1)
		}
		label := e.Text + ": " + e.valueText()
		sel := ""
		if e.Index >= 0 && e.Index < len(e.Options) {
			sel = e.Options[e.Index]
		}
		var chosen []string
		for i, on := range e.Selected {
			if on && i < len(e.Options) {
				chosen = append(chosen, e.Options[i])
			}
		}
		return map[string]string{
			"#custom_text": e.Text, "#custom_tooltip_text": e.Tooltip,
			"#custom_toggle_state": strconv.FormatBool(e.On), "#custom_toggle_enabled": "true",
			"#custom_slider_text": label, "#custom_slider_step_text": label,
			"#custom_slider_value": strconv.FormatFloat(frac, 'f', -1, 64), "#custom_slider_step_value": strconv.Itoa(e.SliderIndex()),
			"#custom_slider_steps": strconv.Itoa(steps), "#custom_slider_enabled": "true", "#custom_slider_timeout": "0",
			"#custom_slider_text_value": e.valueText(), "#custom_slider_step_text_value": e.valueText(),
			"#custom_dropdown_length": strconv.Itoa(len(e.Options)), "#dropdown_option_text": sel,
			"#custom_input_text": e.Input, "#custom_placeholder_text": e.Placeholder, "#custom_input_enabled": "true",
			"#custom_multiselect": strconv.FormatBool(b.data.Open == b.elem+1), "#custom_dropdown": strconv.FormatBool(b.data.Open == b.elem+1), "#multiselect_option_text": strings.Join(chosen, ", "),
			"#custom_multiselect_length": strconv.Itoa(len(e.Options)), "#custom_toggle_focus_id": "",
		}
	case "custom_dropdown", "custom_multiselect":
		opt := ""
		if n.coll >= 0 && n.coll < len(e.Options) {
			opt = e.Options[n.coll]
		}
		on := e.Index == n.coll
		if name == "custom_multiselect" {
			on = n.coll >= 0 && n.coll < len(e.Selected) && e.Selected[n.coll]
		}
		return map[string]string{"#custom_radio_text": opt, "#custom_radio_toggled": strconv.FormatBool(on),
			"#custom_multiselect_text": opt, "#custom_multiselect_toggled": strconv.FormatBool(on)}
	}
	return nil
}

var exprVar = regexp.MustCompile(`\$[A-Za-z0-9_]+`)

// exprVars puts the binding names $variables hold into an expression
// ("($option_tooltip_text_binding_name = ”)"), as the engine does when it reads the file.
func exprVars(expr string, vars map[string]any) string {
	if !strings.Contains(expr, "$") || strings.HasPrefix(expr, "$") {
		return expr
	}
	return exprVar.ReplaceAllStringFunc(expr, func(v string) string {
		if s, ok := vars[v].(string); ok && strings.HasPrefix(s, "#") {
			return s
		}
		return v
	})
}

// sliderFrac is how far along a slider's bar its element's value is (0 to 1).
func (b *uiBuild) sliderFrac(elem int) float64 {
	e := b.elemAt(elem)
	if e == nil {
		return 0
	}
	if n := e.SliderSteps(); n > 1 {
		return float64(e.SliderIndex()) / float64(n-1)
	}
	return 0
}

// placeSlider moves a laid out slider's box to its value and cuts its progress bar there.
func (b *uiBuild) placeSlider(n *uiInst) {
	frac := b.sliderFrac(n.elem)
	var walk func(k *uiInst)
	walk = func(k *uiInst) {
		if !k.visible {
			return
		}
		if k.typ == "slider_box" {
			shiftInst(k, n.x+frac*(n.w-k.w)-k.x)
			return
		}
		if k.name == "slider_progress" || k.name == "slider_progress_hover" {
			k.w *= frac
		}
		for _, c := range k.kids {
			walk(c)
		}
	}
	for _, k := range n.kids {
		walk(k)
	}
}

func shiftInst(k *uiInst, dx float64) {
	k.x += dx
	for _, c := range k.kids {
		shiftInst(c, dx)
	}
}

// emitSlider gives a slider a click area for each of its steps (one for several where they are
// narrower than 2 pixels), and a step slider its step marks.
func (b *uiBuild) emitSlider(n *uiInst, out *DrawList, layer int, acc *[]uiDraw) {
	e := b.elemAt(n.elem)
	if e == nil {
		return
	}
	y0, y1 := n.y, n.y+n.h
	boxW := 0.0
	for _, k := range n.kids {
		if k.visible && k.typ == "slider_box" {
			y0, y1 = math.Min(y0, k.y), math.Max(y1, k.y+k.h)
			boxW = k.w
		}
	}
	steps := e.SliderSteps()
	areas := min(steps, max(1, int(n.w/2)))
	for i := 0; i < areas; i++ {
		v := 0
		if areas > 1 {
			v = int(math.Round(float64(i) * float64(steps-1) / float64(areas-1)))
		}
		x0, x1 := round(n.x+n.w*float64(i)/float64(areas)), round(n.x+n.w*float64(i+1)/float64(areas))
		out.Hits = append(out.Hits, DrawHit{X: x0, Y: round(y0), W: x1 - x0, H: round(y1) - round(y0), Button: HitElement, Key: "value", Arg: n.elem, Val: v})
	}
	if e.Type != "step_slider" || steps < 2 || steps > 40 {
		return
	}
	ids, _ := subst(n.vs()["$slider_step_factory_control_ids"], n.vs(), 0).(map[string]any)
	look := func(kind string) (string, float64, float64) {
		ref, _ := ids[kind].(string)
		d, _ := b.lib.resolved(b.lib.fullName("", strings.TrimPrefix(ref, "@")), 0)
		if d == nil {
			return "", 0, 0
		}
		tex, _ := subst(d["texture"], n.vs(), 0).(string)
		w, h := 2.0, 6.0
		if sz, ok := d["size"].([]any); ok && len(sz) == 2 {
			w, _ = sz[0].(float64)
			h, _ = sz[1].(float64)
		}
		return strings.ToLower(tex), w * b.scale, h * b.scale
	}
	cur := e.SliderIndex()
	for i := 0; i < steps; i++ {
		kind := "slider_step"
		if i <= cur {
			kind = "slider_step_progress"
		}
		tex, w, h := look(kind)
		if tex == "" || w < 1 || h < 1 {
			continue
		}
		if b.lib.textures[tex] == nil {
			out.miss("texture " + tex)
			continue
		}
		cx := n.x + boxW/2 + float64(i)/float64(steps-1)*(n.w-boxW)
		out.Images = append(out.Images, DrawImage{Tex: tex, X: round(cx - w/2), Y: round(n.y + n.h/2 - h/2), W: round(w), H: round(h)})
		*acc = append(*acc, uiDraw{layer + 3, len(*acc), len(out.Images) - 1})
	}
}

// modalHits: while a dropdown's option list is open, a click anywhere else closes it, as on
// Bedrock; the list's own areas come last, so they win where they overlap.
func (b *uiBuild) modalHits(out *DrawList) {
	if b.modal == nil || b.data.Open <= 0 {
		return
	}
	r := b.modal
	inside := func(h DrawHit) bool {
		return float64(h.X) >= r[0]-1 && float64(h.Y) >= r[1]-1 && float64(h.X+h.W) <= r[0]+r[2]+1 && float64(h.Y+h.H) <= r[1]+r[3]+1
	}
	// The texts under the list are not drawn: on Java a text shows through what is drawn over it.
	for i := range out.Texts {
		t := &out.Texts[i]
		if i >= b.modalTexts[0] && i < b.modalTexts[1] {
			continue
		}
		if float64(t.X+t.W) > r[0] && float64(t.X) < r[0]+r[2] && float64(t.Y+9) > r[1] && float64(t.Y) < r[1]+r[3] {
			t.Text = ""
		}
	}
	// The list's own areas are its options (pick, multi); a control under the list (a slider
	// below the dropdown) is covered: it takes no click there.
	var outer, inner []DrawHit
	for _, h := range out.Hits {
		if h.Button == HitElement && h.Arg == b.data.Open-1 && (h.Key == "pick" || h.Key == "multi") {
			inner = append(inner, h)
			continue
		}
		if inside(h) {
			if h.Button == HitScroll { // the list's own scrolling
				inner = append(inner, h)
			}
			continue
		}
		outer = append(outer, DrawHit{X: h.X, Y: h.Y, W: h.W, H: h.H, Button: HitElement, Key: "open", Arg: b.data.Open - 1})
	}
	out.Hits = append(outer, inner...)
}

// sampleCustom is a custom form with every kind of element, for finding the pictures a custom
// form screen draws.
func sampleCustom() []FormElementIn {
	return []FormElementIn{
		{Type: "header", Text: "a"}, {Type: "label", Text: "a"}, {Type: "divider"},
		{Type: "toggle", Text: "a", On: true}, {Type: "toggle", Text: "b"},
		{Type: "slider", Text: "a", Min: 0, Max: 10, Step: 1, Value: 5},
		{Type: "step_slider", Text: "a", Options: []string{"a", "b", "c"}, Index: 1},
		{Type: "dropdown", Text: "a", Options: []string{"a", "b", "c"}},
		{Type: "input", Text: "a", Placeholder: "a"}, {Type: "input", Text: "a", Input: "a"},
		{Type: "multiselect", Text: "a", Options: []string{"a", "b"}, Selected: []bool{true, false}},
	}
}
