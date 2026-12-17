package javapack

import (
	"bytes"
	"image"
	"image/png"
	"testing"
)

// A pack's own custom form screen: its frame, the elements by the factory's controls for their
// types, the submit button.
const testCustomUI = `{
  "namespace": "server_form",
  "custom_form": {
    "type": "panel", "size": [200, 220],
    "controls": [
      { "bg": { "type": "image", "texture": "textures/ui/bg", "size": ["100%", "100%"] } },
      { "items@server_form.items": {} },
      { "submit": { "type": "button", "size": [60, 20], "anchor_from": "bottom_middle", "anchor_to": "bottom_middle",
          "$pressed_button_name": "button.submit_custom_form", "default_control": "default",
          "controls": [ { "default": { "type": "image", "texture": "textures/ui/bg" } } ] } }
    ]
  },
  "items": {
    "type": "stack_panel", "size": ["100%", "100%c"], "anchor_from": "top_left", "anchor_to": "top_left",
    "factory": { "name": "f", "control_ids": { "label": "@server_form.lbl", "toggle": "@server_form.tog",
      "slider": "@server_form.sld", "dropdown": "@server_form.tog", "input": "@server_form.inp" } },
    "collection_name": "custom_form",
    "bindings": [ { "binding_name": "#custom_form_length", "binding_name_override": "#collection_length" } ]
  },
  "lbl": { "type": "label", "text": "#custom_text", "size": ["100%", 10],
    "bindings": [ { "binding_name": "#custom_text", "binding_type": "collection", "binding_collection_name": "custom_form" } ] },
  "tog": { "type": "panel", "size": ["100%", 20], "controls": [ { "t@common.toggle": {
    "size": [30, 16], "$toggle_name": "x", "$toggle_grid_collection_name": "custom_form",
    "$checked_control": "server_form.on", "$unchecked_control": "server_form.off" } } ] },
  "on": { "type": "image", "texture": "textures/ui/on" },
  "off": { "type": "image", "texture": "textures/ui/off" },
  "sld": { "type": "panel", "size": ["100%", 20], "controls": [ { "s": {
    "type": "slider", "size": [110, 10], "anchor_from": "left_middle", "anchor_to": "left_middle", "default_control": "bar",
    "controls": [
      { "slider_box": { "type": "slider_box", "size": [10, 16], "default_control": "d",
          "controls": [ { "d": { "type": "image", "texture": "textures/ui/knob" } } ] } },
      { "bar": { "type": "image", "texture": "textures/ui/bg" } }
    ] } } ] },
  "inp": { "type": "edit_box", "size": ["100%", 20], "controls": [ { "box": { "type": "image", "texture": "textures/ui/bg" } } ] }
}`

func testCustomLib(t *testing.T) *uiLib {
	var buf bytes.Buffer
	png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 4, 4)))
	files := map[string][]byte{"ui/server_form.json": []byte(testCustomUI)}
	for _, n := range []string{"bg", "on", "off", "knob"} {
		files["textures/ui/"+n+".png"] = buf.Bytes()
	}
	lib := loadUILib([]*Source{{files: files}})
	if lib.croot != "server_form.custom_form" {
		t.Fatalf("custom form root %q", lib.croot)
	}
	return lib
}

func TestDrawCustomForm(t *testing.T) {
	lib := testCustomLib(t)
	elems := []FormElementIn{
		{Type: "label", Text: "Hello"},
		{Type: "toggle", Text: "On", On: true},
		{Type: "slider", Text: "Speed", Min: 0, Max: 4, Step: 1, Value: 2},
		{Type: "dropdown", Text: "Pick", Options: []string{"a", "b"}},
		{Type: "input", Text: "Name"},
		{Type: "header", Text: "no control for it"},
	}
	d := &DrawData{Title: "T", Custom: elems, Toggles: map[string]bool{}, Scroll: map[string]int{}}
	dl, ok := lib.layoutAt(d, 1)
	if !ok {
		t.Fatalf("not drawn: %v", dl.Missing)
	}
	count := map[string]int{}
	var submit bool
	for _, h := range dl.Hits {
		switch h.Button {
		case HitElement:
			count[h.Key]++
			want := map[string]int{"toggle": 1, "value": 2, "open": 3, "text": 4}[h.Key]
			if h.Arg != want {
				t.Errorf("%s acts on element %d, want %d", h.Key, h.Arg, want)
			}
		case HitSubmit:
			submit = true
		}
	}
	if count["toggle"] != 1 || count["value"] != 5 || count["open"] != 1 || count["text"] != 1 || !submit {
		t.Errorf("click areas %v, submit %v", count, submit)
	}
	var on, knob int
	knobX := func(dl *DrawList) int {
		for _, im := range dl.Images {
			if im.Tex == "textures/ui/knob" {
				return im.X
			}
		}
		return -1
	}
	for _, im := range dl.Images {
		switch im.Tex {
		case "textures/ui/on":
			on++
		case "textures/ui/knob":
			knob++
		}
	}
	if on != 1 || knob != 1 {
		t.Errorf("%d checked toggles, %d slider boxes", on, knob)
	}
	// The slider's box goes with its value: its middle at value * length, 110 pixels over 4 steps.
	x2 := knobX(dl)
	elems[2].Value = 4
	dl4, _ := lib.layoutAt(d, 1)
	if got := knobX(dl4) - x2; got != 55 {
		t.Errorf("slider box moved %d pixels from 2 to 4, want 55", got)
	}
	// A toggle turned off is drawn unchecked.
	elems[1].On = false
	dlOff, _ := lib.layoutAt(d, 1)
	for _, im := range dlOff.Images {
		if im.Tex == "textures/ui/on" {
			t.Error("toggle still drawn checked")
		}
	}
}

func TestSliderSteps(t *testing.T) {
	for _, c := range []struct {
		e     FormElementIn
		steps int
		index int
	}{
		{FormElementIn{Type: "slider", Min: 0, Max: 100, Step: 5, Value: 52}, 21, 10},
		{FormElementIn{Type: "slider", Min: 1, Max: 2, Step: 0, Value: 9}, 2, 1},
		{FormElementIn{Type: "slider", Min: 3, Max: 3}, 1, 0},
		{FormElementIn{Type: "step_slider", Options: []string{"a", "b", "c"}, Index: 7}, 3, 2},
	} {
		if s, i := c.e.SliderSteps(), c.e.SliderIndex(); s != c.steps || i != c.index {
			t.Errorf("%+v: %d steps at %d, want %d at %d", c.e, s, i, c.steps, c.index)
		}
	}
	e := FormElementIn{Type: "slider", Min: 0, Max: 1, Step: 0.3}
	if v := e.StepValue(4); v != 1 {
		t.Errorf("step past the end: %v", v)
	}
}
