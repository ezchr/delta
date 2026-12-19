package jsonui

import (
	"testing"
)

type memPack map[string]string

func (p memPack) File(name string) ([]byte, bool) { s, ok := p[name]; return []byte(s), ok }

type fixedFont struct{}

func (fixedFont) Advance(rune, bool) float64 { return 6 }
func (fixedFont) NeedsUnicode(string) bool   { return false }

// A form screen that picks its body from title codes the way server packs do (Zeqa-style):
// conditional collection panels whose #visible is a view binding of $variables against the title,
// each a factory sized from its property_bag's #collection_length (a list of control ids given
// by a $variable), the body a template grid whose texture is a $variable expression.
var routingPack = memPack{
	"ui/_ui_defs.json":          `{"ui_defs":["ui/server_form.json","ui/forms.json"]}`,
	"ui/_global_variables.json": `{"$grid":"§j","$list":"§l§i"}`,
	"ui/server_form.json": `{
  "namespace": "server_form",
  "third_party_server_screen": {"type": "screen", "controls": [{"content@server_form.main": {}}]},
  "main": {"type": "panel", "controls": [{"server_form_factory": {"type": "factory",
    "control_ids": {"long_form": "@server_form.long_router"}}}]},
  "long_router": {"type": "panel", "controls": [
    {"title@server_form.title_t": {}},
    {"default@server_form.route": {"$c": "((#t - $grid - $list) = #t)", "$e": {"_r_": "@forms.plain"}}},
    {"grid@server_form.route": {"$c": "(not ((#t - $grid) = #t))", "$e": {"_r_": "@forms.grid"}}},
    {"list@server_form.route": {"$c": "(not ((#t - $list) = #t))", "$e": {"_r_": "@forms.missing"}}}
  ]},
  "route": {"type": "collection_panel", "visible": false, "collection_name": "_r_",
    "factory": {"name": "_r_", "control_ids": "$e"},
    "property_bag": {"#collection_length": ["_r_"]},
    "bindings": [
      {"binding_type": "view", "source_control_name": "title", "source_property_name": "#t", "target_property_name": "#t"},
      {"binding_type": "view", "source_property_name": "$c", "target_property_name": "#visible"},
      {"binding_name": "#no_such_global", "binding_name_override": "#collection_length"}
    ]},
  "title_t": {"type": "panel", "bindings": [
    {"binding_name": "#title_text"},
    {"binding_type": "view", "source_property_name": "('§_' + #title_text)", "target_property_name": "#t"}
  ]}
}`,
	"ui/forms.json": `{
  "namespace": "forms",
  "plain": {"type": "panel", "size": [100, 20], "controls": [{"text": {"type": "label", "text": "#form_text"}}]},
  "grid": {"type": "panel", "size": [170, "100%c"], "controls": [{"cells": {"type": "grid", "size": ["100%", "100%c"],
    "grid_item_template": "forms.cell", "grid_rescaling_type": "horizontal", "collection_name": "form_buttons",
    "bindings": [{"binding_name": "#form_button_length", "binding_name_override": "#maximum_grid_items"}]}}]},
  "cell": {"type": "panel", "size": ["50%", 30], "$kind|default": "dark", "$style|default": "",
    "controls": [{"bg": {"type": "image", "texture": "('textures/ui/' + $kind + '/unchecked' + $style)"}}]}
}`,
}

func routeScreen(t *testing.T, title string, buttons int) *Screen {
	t.Helper()
	d := LoadDefs([]Pack{routingPack})
	btns := make([]any, buttons)
	for i := range btns {
		btns[i] = map[string]any{"text": "b"}
	}
	s, err := RunFormUnits(d, map[string]any{"type": "form", "title": title, "content": "body", "buttons": btns}, 640, 360, 2,
		Options{Fonts: Fonts{Default: fixedFont{}}})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// shownRoutes lists the visible routes and what each one's factory made.
func shownRoutes(s *Screen) map[string][]string {
	out := map[string][]string{}
	s.Root.Walk(func(c *Control) {
		if c.CollName == "_r_" && c.Visible {
			var made []string
			for _, k := range c.Children {
				made = append(made, k.Ref)
			}
			out[c.Name] = made
		}
	})
	return out
}

func TestRoutingByTitleCodes(t *testing.T) {
	r := shownRoutes(routeScreen(t, "Menu", 3))
	if len(r) != 1 || len(r["default"]) != 1 || r["default"][0] != "forms.plain" {
		t.Fatalf("plain title: %v", r)
	}
	r = shownRoutes(routeScreen(t, "§jMenu", 3))
	if len(r) != 1 || len(r["grid"]) != 1 || r["grid"][0] != "forms.grid" {
		t.Fatalf("grid title: %v", r)
	}
	// A route whose control the pack does not have makes nothing (the client logs it).
	r = shownRoutes(routeScreen(t, "§l§iMenu", 3))
	if len(r) != 1 || len(r["list"]) != 0 {
		t.Fatalf("list title: %v", r)
	}
}

func TestGridColumnsAndTextureExpression(t *testing.T) {
	s := routeScreen(t, "§jMenu", 3)
	var cells []*Control
	s.Root.Walk(func(c *Control) {
		if c.IsGridItem && shownChainTest(c) {
			cells = append(cells, c)
		}
	})
	if len(cells) != 3 {
		t.Fatalf("%d cells", len(cells))
	}
	// 170 wide, cells 50%: two columns.
	if cells[0].Rect[1] != cells[1].Rect[1] || cells[2].Rect[0] != cells[0].Rect[0] || cells[2].Rect[1] <= cells[0].Rect[1] {
		t.Fatalf("cells not in two columns: %v %v %v", cells[0].Rect, cells[1].Rect, cells[2].Rect)
	}
	var tex any
	cells[0].Walk(func(c *Control) {
		if c.Name == "bg" {
			tex = c.Props["texture"]
		}
	})
	if tex != "textures/ui/dark/unchecked" {
		t.Fatalf("texture %q", tex)
	}
}

func shownChainTest(c *Control) bool {
	for p := c; p != nil; p = p.Parent {
		if !p.Visible {
			return false
		}
	}
	return true
}

func TestPathOverrideAndNamedFactoryID(t *testing.T) {
	game := memPack{
		"ui/_ui_defs.json": `{"ui_defs":["ui/hud_screen.json"]}`,
		"ui/hud_screen.json": `{"namespace": "hud",
  "hud_screen": {"type": "screen", "controls": [{"area": {"type": "panel", "factory": {"name": "title_factory",
    "control_ids": {"hud_title_text": "hud_title_text@hud.hud_title_text"}}}}]},
  "hud_title_text": {"type": "panel", "controls": [{"title_frame": {"type": "panel", "controls": [
    {"title": {"type": "label", "text": "#text", "bindings": [{"binding_name": "#hud_title_text_string", "binding_name_override": "#text"}]}}]}}]}
}`,
	}
	pack := memPack{
		// No namespace: the file is the game's hud_screen.json, changed.
		"ui/hud_screen.json": `{"hud_title_text/title_frame": {"bindings": [{"binding_type": "view", "source_control_name": "title",
  "source_property_name": "((#text - 'data:') = #text)", "target_property_name": "#visible"}]}}`,
	}
	d := LoadDefs([]Pack{game, pack})
	for _, title := range []string{"Hello", "data:42"} {
		s := NewScreen(d, NewForm(map[string]any{"type": "form"}), 640, 360)
		s.Layout = &Layout{Fonts: Fonts{Default: fixedFont{}}}
		s.Data.Global = func(n string) (any, bool) {
			if n == "#hud_title_text_string" {
				return title, true
			}
			return nil, false
		}
		if err := s.Build("hud.hud_screen"); err != nil {
			t.Fatal(err)
		}
		made := s.RequestFactory("title_factory", "hud_title_text", nil, nil)
		s.InputEvent()
		s.Run(6)
		if len(made) != 1 || len(made[0].Children) != 1 || made[0].Children[0].Name != "hud_title_text" {
			t.Fatalf("factory made %v", made)
		}
		shown := false
		made[0].Children[0].Walk(func(c *Control) {
			if c.Name == "title" && shownChainTest(c) {
				shown = true
			}
		})
		if want := title == "Hello"; shown != want {
			t.Fatalf("%q shown %v, want %v", title, shown, want)
		}
	}
}
