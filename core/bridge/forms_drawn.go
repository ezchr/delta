package bridge

import (
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/ezchr/delta/bedrockpack/javapack"
	"github.com/ezchr/go-mcjava/latest"
	"github.com/ezchr/go-mcjava/text"
	"github.com/ezchr/go-mcjava/wire"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// Drawn form screens: an action form that the server's resource pack shows as a screen of its
// own (JSON UI in ui/server_form.json) is drawn in the Java dialog as that screen: its pictures,
// texts and buttons where the Bedrock client puts them (javapack/uidraw_*.go lays it out and
// makes the lines of glyphs). A button is a click area of the body's text: a click answers the
// form with the button's number, as a Bedrock tap does. The pack's toggles flip and its
// scrolling panels scroll here, without the server (a redraw: one dialog packet).
//
// A dialog stays open after a click on its text, so after a button the dialog is closed when the
// server sends no other form soon (drawnCloseAfter); a form that comes replaces it at once.
//
// Shown only when the client loaded the converted pack (the glyphs are in it) and the layout
// has nothing the drawing does not know; else the form is the plain dialog of forms.go.
// Clients older than 1.21.6 have no dialogs at all: Delta's oldest client is 26.2, and a proxy
// that lets older clients in (ViaBackwards) shows dialogs its own way.

// formDrawOn is [core.options] form_draw.
var formDrawOn = true

// gameUI is [core.options] game_ui: the game's own resource pack folder (its ui/ and
// textures/ui/), which servers' screens build on; nil when not given.
var gameUI struct {
	src *javapack.Source
	dir string
}

func setGameUI(dir string, log *slog.Logger) {
	if dir == gameUI.dir {
		return
	}
	gameUI.dir, gameUI.src = dir, nil
	if dir == "" {
		return
	}
	src, err := javapack.ReadDir(dir)
	if err != nil {
		log.Warn("game_ui: cannot read the folder", "dir", dir, "err", err)
		return
	}
	gameUI.src = src
}

// drawAction prefixes the id of a drawn dialog's click events: delta:fd/<form>/<area>.
const drawAction = ProductName + ":fd/"

// drawnCloseAfter is how long a clicked screen stays up waiting for the server's next form.
const drawnCloseAfter = 600 * time.Millisecond

// drawnState is the drawn screen on the player's screen.
type drawnState struct {
	form  uint32
	shown bool
	seq   uint64 // counts the forms shown, drawn or not
	data  *javapack.DrawData
	hits  []javapack.DrawHit
	title string
	npc   bool // an NPC dialogue drawn (npc.go), not a form
}

// showDrawnForm draws the form if the pack has a screen for it. p.mu is held.
func (p *Player) showDrawnForm(id uint32, bf *bedrockForm) bool {
	d := &p.drawn
	d.seq++
	if !formDrawOn || (bf.Type != "form" && bf.Type != "modal") || p.packs.failed {
		return false
	}
	jp := p.packFor()
	if jp == nil || jp.res == nil || jp.res.Draw == nil {
		return false
	}
	var content string
	_ = json.Unmarshal(bf.Content, &content)
	data := &javapack.DrawData{Title: string(bf.Title), Body: content, Small: p.settings().menuSmall(), ItemTexture: p.itemTexture}
	elems := bf.Buttons
	if len(elems) == 0 {
		elems = bf.Elements
	}
	if bf.Type == "modal" {
		// A message form is shown with the long form's screen and its two buttons: the first
		// answers true, the second false (formResponse).
		data.Buttons = []javapack.FormButtonIn{{Text: string(bf.Button1)}, {Text: string(bf.Button2)}}
		elems = nil
	}
	for _, e := range elems {
		if e.Type == "" || e.Type == "button" {
			data.Buttons = append(data.Buttons, javapack.FormButtonIn{Text: string(e.Text), Image: e.Image.Data})
		}
	}
	// The same screen again (a tab, a buy): its toggles and scrolling stay as they were.
	if d.shown && d.data != nil && d.title == data.Title {
		data.Toggles, data.Scroll = d.data.Toggles, d.data.Scroll
	}
	if data.Toggles == nil {
		data.Toggles = map[string]bool{}
	}
	if data.Scroll == nil {
		data.Scroll = map[string]int{}
	}
	return p.drawForm(id, data, jp.res.Draw)
}

func (p *Player) drawForm(id uint32, data *javapack.DrawData, atlas *javapack.DrawAtlas) bool {
	start := time.Now()
	dl, ok := atlas.LayoutForm(data)
	if !ok {
		if dl != nil && len(dl.Missing) > 0 {
			p.log.Debug("form screen not drawn", "missing", strings.Join(dl.Missing, ", "))
		}
		return false
	}
	c := atlas.Compile(dl)
	w := p.pk()
	w.VarInt(0) // a dialog given inline
	w.Byte(text.TagCompound)
	text.StringTag(w, "type", "minecraft:notice")
	title := text.Plain(" ")
	text.ComponentTag(w, "title", &title)
	text.BoolTag(w, "pause", false)
	text.StringTag(w, "after_action", "none")
	text.ListStart(w, "body", text.TagCompound, 1)
	text.StringTag(w, "type", "minecraft:plain_message")
	text.Key(w, text.TagCompound, "contents")
	writeDrawnLines(w, c, id)
	// The text area is the width less 4 pixels each side; one more for the last glyph's spacing.
	text.IntTag(w, "width", int32(min(1024, c.Width+9)))
	w.Byte(text.TagEnd)
	text.Key(w, text.TagCompound, "action")
	writeButton(w, text.Translatable("gui.done"), int32(id), -2) // closes the action compound
	w.Byte(text.TagEnd)
	p.send(latest.ClientboundPlayShowDialog, w)
	p.drawn = drawnState{form: id, shown: true, seq: p.drawn.seq, data: data, hits: c.Hits, title: data.Title}
	p.log.Debug("form drawn", "id", id, "size", strconv.Itoa(dl.W)+"x"+strconv.Itoa(dl.H), "lines", len(c.Lines),
		"areas", len(c.Hits), "took", time.Since(start).Round(time.Microsecond), "missing", strings.Join(c.Missing, ", "))
	return true
}

// writeDrawnLines writes the body's text: a compound whose children are the lines' runs, the
// lines joined by line breaks.
func writeDrawnLines(w *wire.Writer, c *javapack.Compiled, form uint32) {
	n := 0
	for i, l := range c.Lines {
		n += len(l)
		if i > 0 {
			n++
		}
	}
	text.StringTag(w, "text", "")
	text.ListStart(w, "extra", text.TagCompound, n)
	prefix := drawAction + strconv.FormatUint(uint64(form), 10) + "/"
	for i, l := range c.Lines {
		if i > 0 {
			text.StringTag(w, "text", "\n")
			w.Byte(text.TagEnd)
		}
		for _, r := range l {
			text.StringTag(w, "text", r.Text)
			text.StringTag(w, "font", r.Font)
			text.StringTag(w, "color", "#"+hex6(r.Color))
			text.ByteTag(w, "bold", boolByte(r.Bold))
			text.ByteTag(w, "italic", boolByte(r.Italic))
			text.ByteTag(w, "underlined", 0)
			text.ByteTag(w, "strikethrough", 0)
			text.ByteTag(w, "obfuscated", 0)
			text.IntTag(w, "shadow_color", 0)
			if r.Click >= 0 {
				text.Key(w, text.TagCompound, "click_event")
				text.StringTag(w, "action", "custom")
				text.StringTag(w, "id", prefix+strconv.Itoa(r.Click))
				w.Byte(text.TagEnd)
			}
			w.Byte(text.TagEnd)
		}
	}
	w.Byte(text.TagEnd)
}

func boolByte(b bool) byte {
	if b {
		return 1
	}
	return 0
}

func hex6(c uint32) string {
	s := strconv.FormatUint(uint64(c&0xFFFFFF), 16)
	return strings.Repeat("0", 6-len(s)) + s
}

func init() {
	OnJavaStop(latest.ServerboundPlayCustomClickAction, func(p *Player, r *wireReader) (bool, error) {
		id := r.String(32767)
		rest, ok := strings.CutPrefix(id, drawAction)
		if r.Err != nil || !ok {
			return false, nil
		}
		form, area, _ := strings.Cut(rest, "/")
		f, err1 := strconv.ParseUint(form, 10, 32)
		a, err2 := strconv.Atoi(area)
		if err1 == nil && err2 == nil {
			p.drawnClicked(uint32(f), a)
		}
		return true, nil
	})
}

// drawnClicked is a click on area a of the drawn screen of form f. p.mu is held.
func (p *Player) drawnClicked(f uint32, a int) {
	d := &p.drawn
	if !d.shown || d.form != f || a < 0 || a >= len(d.hits) {
		return
	}
	h := d.hits[a]
	switch h.Button {
	case javapack.HitToggle:
		on := !d.data.Toggles[h.Key]
		if h.Arg == 1 { // a radio group: this one on, the others off
			on = true
			name, _, _ := strings.Cut(h.Key, "#")
			for k := range d.data.Toggles {
				if strings.HasPrefix(k, name+"#") {
					d.data.Toggles[k] = false
				}
			}
		}
		d.data.Toggles[h.Key] = on
		p.redrawDrawn()
	case javapack.HitScroll:
		d.data.Scroll[h.Key] = max(0, d.data.Scroll[h.Key]+h.Arg*5*9) // whole lines: the pictures' bands stay as cut
		p.redrawDrawn()
	case javapack.HitClose:
		d.shown = false
		if d.npc {
			p.npcEnd(true)
			return
		}
		p.answerDrawn(f, -2)
		p.send(latest.ClientboundPlayClearDialog, p.pk())
	default:
		if h.Button < 0 {
			return
		}
		if d.npc {
			p.npcButton(int32(h.Button)) // the NPC dialogue waits for the server (npc.go)
			return
		}
		p.answerDrawn(f, int32(h.Button))
		seq := d.seq
		d.shown = false
		p.after(drawnCloseAfter, "drawn form close", func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.drawn.seq == seq { // no form came: the screen closes as on Bedrock
				p.send(latest.ClientboundPlayClearDialog, p.pk())
			}
		})
	}
}

func (p *Player) redrawDrawn() {
	jp := p.packFor()
	if jp == nil || jp.res == nil || jp.res.Draw == nil {
		return
	}
	if _, ok := p.win.forms.open[p.drawn.form]; !ok && !p.drawn.npc {
		return
	}
	npc := p.drawn.npc
	p.drawForm(p.drawn.form, p.drawn.data, jp.res.Draw)
	p.drawn.npc = npc
}

// answerDrawn answers the form with a button (-2: closed).
func (p *Player) answerDrawn(fid uint32, button int32) {
	fs := &p.win.forms
	f, ok := fs.open[fid]
	if !ok || p.rem == nil {
		return
	}
	delete(fs.open, fid)
	resp, _ := formResponse(f, button, nil)
	if resp == nil {
		p.Write(&packet.ModalFormResponse{FormID: fid, CancelReason: protocol.Option[uint8](packet.ModalFormCancelReasonUserClosed)})
		return
	}
	p.Write(&packet.ModalFormResponse{FormID: fid, ResponseData: protocol.Option(resp)})
}

// itemTexture is the Bedrock picture of a server item for a drawn item renderer: by the
// item's Java counterpart.
func (p *Player) itemTexture(idAux int) string {
	name := p.itemName(int32(idAux / 65536))
	if name == "" {
		return ""
	}
	// The item's Java counterpart (the bridge's item mapping, so renamed and block items too),
	// drawn with the client's own item or block picture.
	if j := javaItemName(name, int16(idAux%65536), ""); j != "" {
		return "java/" + strings.TrimPrefix(j, "minecraft:")
	}
	return "textures/items/" + strings.TrimPrefix(name, "minecraft:")
}

// npcDrawBase keeps a drawn NPC dialogue's click ids apart from forms' (form ids count up from 0).
const npcDrawBase = 1 << 30

// showDrawnNPC draws the open NPC dialogue with the pack's own NPC screen (npc_interact), when
// the pack changes it. p.mu is held.
func (p *Player) showDrawnNPC() bool {
	if !formDrawOn || p.packs.failed {
		return false
	}
	jp := p.packFor()
	if jp == nil || jp.res == nil || jp.res.Draw == nil {
		return false
	}
	n := &p.npc
	data := &javapack.DrawData{NPC: true, Title: n.title, Body: n.body, Small: p.settings().menuSmall(),
		ItemTexture: p.itemTexture, Toggles: map[string]bool{}, Scroll: map[string]int{}}
	for _, b := range n.buttons {
		data.Buttons = append(data.Buttons, javapack.FormButtonIn{Text: b.label})
	}
	p.drawn.seq++
	if !p.drawForm(uint32(npcDrawBase+n.id&0xFFFFFF), data, jp.res.Draw) {
		return false
	}
	p.drawn.npc = true
	return true
}
