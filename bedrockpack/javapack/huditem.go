package javapack

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/ezchr/delta/bedrockpack/jsonui"
)

// Item pictures on the HUD: a control of type "custom" with the renderer inventory_item_renderer
// and an item's name in its property bag ("#item_name": "minecraft:clock"). Java's client has the
// item's picture, so the element's font points at the client's own texture and nothing is copied.
// A block, which both games draw as a small model, is its flat picture, as on drawn screens.
//
// The clock and the compasses have a picture for every position of their hands: the element's font
// has a glyph for each, and the bridge says which one is shown (HudGlobals, HudFrameKey).
//
// A renderer whose item a binding gives (a slot of the inventory) has no fixed picture: reported.

// hudMaxItems is the most item pictures of an overlay (besides its hudMaxElems other elements).
const hudMaxItems = 64

// HudMoving are the items with a picture for every position, and how many each has.
var HudMoving = map[string]int{"clock": 64, "compass": 32, "recovery_compass": 32}

// HudFrameKey is the HudGlobals key of the position a moving item's picture shows ("0" on).
func HudFrameKey(item string) string { return "item:" + item }

// hudGlyph is the character of an element's glyph i (a moving item's position i).
func hudGlyph(i int) string { return string(rune(0xE000 + i)) }

// hudDraws reports whether the overlay has elements for this kind of control.
func hudDraws(c *jsonui.Control) bool {
	return c.Type == "image" || c.Type == "label" || hudIsItem(c)
}

// hudIsItem reports whether a control draws an item.
func hudIsItem(c *jsonui.Control) bool {
	return c.Type == "custom" && c.PropStr("renderer") == "inventory_item_renderer"
}

// hudItemName is the item a control draws ("" when a binding gives it).
func hudItemName(c *jsonui.Control) string {
	n, _ := c.Bag["#item_name"].(string)
	if strings.HasPrefix(n, "#") || strings.HasPrefix(n, "$") {
		return ""
	}
	return n
}

// hudItemFiles are the client's textures that show a Java item: one, or one per position.
func hudItemFiles(item string) []string {
	idx := vanillaIconIndex()
	if n := HudMoving[item]; n > 0 {
		var out []string
		for i := 0; i < n; i++ {
			f := fmt.Sprintf("item/%s_%02d", item, i)
			if _, ok := idx[f]; !ok {
				return nil
			}
			out = append(out, f)
		}
		return out
	}
	if f := vanillaItemFile(item); f != "" {
		return []string{f}
	}
	return nil
}

// item adds an item's picture in the box x, y, w, h.
func (ui *hudUI) item(c *jsonui.Control, x, y, w, h lin, layer float64) {
	name := hudItemName(c)
	if name == "" {
		ui.report(c.Name, "item of an inventory slot is not drawn")
		return
	}
	if ui.items >= hudMaxItems {
		ui.report(c.Name, "more than %d items", hudMaxItems)
		return
	}
	java := name
	if ui.b.in.JavaItem != nil {
		if j := ui.b.in.JavaItem(name); j != "" {
			java = j
		}
	}
	java = strings.TrimPrefix(java, "minecraft:")
	files := hudItemFiles(java)
	if len(files) == 0 {
		ui.report(c.Name, "no picture of the item %s", name)
		return
	}
	e := HudElem{Name: c.Name, Files: files}
	if len(files) > 1 {
		e.Moving = java
	}
	ui.gamePictures(e, x, y, w, h, c.Alpha, layer)
	ui.items++
}

// gamePicture is the client's own texture for one of the game's item or block textures a pack
// names and does not have itself ("" none).
func gamePicture(tex string) string {
	tex = strings.TrimSuffix(strings.ToLower(tex), ".png")
	var file string
	if rel, ok := strings.CutPrefix(tex, "textures/items/"); ok {
		file, _ = javaTextureFor("item", rel)
	} else if rel, ok := strings.CutPrefix(tex, "textures/blocks/"); ok {
		file, _ = javaTextureFor("block", rel)
	}
	if _, ok := vanillaIconIndex()[file]; !ok {
		return ""
	}
	return file
}

// gamePictures adds an element of the client's own textures (e.Files) in the box x, y, w, h.
func (ui *hudUI) gamePictures(e HudElem, x, y, w, h lin, alpha, layer float64) {
	e.Image, e.GlyphH = true, iconCell
	for _, f := range e.Files {
		adv := iconCell + 1
		if a, ok := gameIconAdvance[f]; ok {
			adv = int(a)
		}
		e.Advances = append(e.Advances, adv)
	}
	size := glslFloat(iconCell)
	ui.add(e, hudLayout{x: x, y: y, sx: "(" + w.glsl("ui.x") + "/" + size + ")", sy: "(" + h.glsl("ui.y") + "/" + size + ")", alpha: alpha}, layer)
}

// frame is the glyph an item's picture shows with the globals g, and its advance.
func (e *HudElem) frame(g HudGlobals) (string, int) {
	i := 0
	if e.Moving != "" {
		i, _ = strconv.Atoi(g[HudFrameKey(e.Moving)])
	}
	if i < 0 || i >= len(e.Advances) {
		i = 0
	}
	return hudGlyph(i), e.Advances[i]
}

// Moving reports whether the overlay shows a moving item.
func (o *HudOverlay) Moving() bool {
	for i := range o.Elems {
		if o.Elems[i].Moving != "" {
			return true
		}
	}
	return false
}
