package jsonui

import (
	"maps"
	"testing"
)

// A horizontally rescaling grid has the width its columns do not use on both sides alike; the
// columns are the ones that fit, also when fewer items are there.
func TestHorizontalGridCentred(t *testing.T) {
	pack := maps.Clone(routingPack)
	pack["ui/forms.json"] = `{
  "namespace": "forms",
  "plain": {"type": "panel", "size": [100, 20]},
  "grid": {"type": "panel", "size": [325, 200], "controls": [{"cells": {"type": "grid", "size": ["100%", "100%"],
    "grid_item_template": "forms.cell", "grid_rescaling_type": "horizontal", "collection_name": "form_buttons",
    "bindings": [{"binding_name": "#form_button_length", "binding_name_override": "#maximum_grid_items"}]}}]},
  "cell": {"type": "panel", "size": [100, 90]}
}`
	for _, n := range []int{1, 4} {
		btns := make([]any, n)
		for i := range btns {
			btns[i] = map[string]any{"text": "b"}
		}
		s, err := RunFormUnits(LoadDefs([]Pack{pack}), map[string]any{"type": "form", "title": "§jMenu", "content": "", "buttons": btns}, 640, 360, 2,
			Options{Fonts: Fonts{Default: fixedFont{}}})
		if err != nil {
			t.Fatal(err)
		}
		var grid *Control
		var xs []float64
		s.Root.Walk(func(c *Control) {
			if c.Name == "cells" {
				grid = c
			}
			if c.IsGridItem && shownChainTest(c) {
				xs = append(xs, c.Rect[0])
			}
		})
		if grid == nil || len(xs) != n {
			t.Fatalf("%d buttons: %d cells", n, len(xs))
		}
		for i, x := range xs {
			if want := grid.Rect[0] + 12.5 + float64(i%3)*100; x != want {
				t.Errorf("%d buttons: cell %d at %v, want %v", n, i, x, want)
			}
		}
	}
}
