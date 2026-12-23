package bridge

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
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
// A custom form is drawn the same way, its elements in their order with the controls the pack's
// form factory makes for them (javapack/uidraw_custom.go): a click on a toggle flips it, on a
// slider's step sets it, on a dropdown opens its option list (or, when the list cannot be drawn,
// takes the next option), on a text box opens a small dialog with one text field whose Done
// comes back to the drawn form. The values stay here between the redraws; the server only gets
// the whole answer, in element order, on submit (closed when the player closes the form).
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
	mu  sync.RWMutex // packs are converted while it is fetched (gameui.go)
	src *javapack.Source
	dir string
}

func gameUINow() (*javapack.Source, string) {
	gameUI.mu.RLock()
	defer gameUI.mu.RUnlock()
	return gameUI.src, gameUI.dir
}

func setGameUI(dir string, log *slog.Logger) {
	javapack.JSONUILog = func(msg string) { log.Info(msg) }
	gameUI.mu.Lock()
	defer gameUI.mu.Unlock()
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
	// The game's texts: a game_ui folder copied with only ui/ and textures/ would show lang keys
	// (gui.submit) on the drawn screens; the built-in English is used then.
	src.AddMissing("texts/en_US.lang", embeddedLang)
	gameUI.src = src
}

// drawnSlack is how much wider than its lines a drawn dialog is.
const drawnSlack = 16

// drawAction prefixes the id of a drawn dialog's click events: delta:fd/<form>/<area>.
const drawAction = ProductName + ":fd/"

// drawnCloseAfter is how long a clicked screen waits for the server's next form when the server
// does not answer NetworkStackLatency (BDS does not), plus the round trip (closeDrawnSoon): a
// script's next form (show in the response's then) comes the tick after the server read the
// answer, measured 25-100 ms after the click on BDS; 3 ticks leave a tick to spare.
// drawnCloseMax caps it.
const (
	drawnCloseAfter = 150 * time.Millisecond
	drawnCloseMax   = 250 * time.Millisecond
)

// drawnState is the drawn screen on the player's screen.
type drawnState struct {
	form  uint32
	shown bool
	seq   uint64 // counts the forms shown, drawn or not
	data  *javapack.DrawData
	hits  []javapack.DrawHit
	title string
	npc   bool // an NPC dialogue drawn (npc.go), not a form
	text  int  // the custom form element whose text dialog is open, + 1 (0: none)
	// wait is the NetworkStackLatency asked of the server after a click (closeDrawnSoon); -1
	// when the screen waits for the timer only, 0 when it does not wait.
	wait int64
}

// The buttons of a drawn custom form's text dialog (formClicked): its text taken, or not.
const (
	drawnTextDone   = -10
	drawnTextCancel = -11
)

// showDrawnForm draws the form if the pack has a screen for it. p.mu is held.
func (p *Player) showDrawnForm(id uint32, bf *bedrockForm) bool {
	d := &p.drawn
	d.seq++
	if !formDrawOn || (bf.Type != "form" && bf.Type != "modal" && bf.Type != "custom_form") || p.packs.failed {
		return false
	}
	jp := p.packFor()
	if jp == nil || jp.res == nil || jp.res.Draw == nil {
		return false
	}
	if bf.Type == "custom_form" {
		data := &javapack.DrawData{Title: string(bf.Title), Small: p.menuSmallNow(), ItemTexture: p.itemTexture,
			Custom: customElements(bf), Toggles: map[string]bool{}, Scroll: map[string]int{}}
		return p.drawForm(id, data, jp.res.Draw)
	}
	var content string
	_ = json.Unmarshal(bf.Content, &content)
	data := &javapack.DrawData{Title: string(bf.Title), Body: content, Small: p.menuSmallNow(), ItemTexture: p.itemTexture}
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
	dumpForm(data) // option form_dump: the form as a preview sample
	dl, ok := atlas.LayoutForm(data)
	if !ok {
		if dl != nil && len(dl.Missing) > 0 {
			p.log.Debug("form screen not drawn", "missing", strings.Join(dl.Missing, ", "))
		}
		return false
	}
	c := atlas.Compile(dl)
	menu := javapack.MenuOriginal
	if data.Small {
		menu = javapack.MenuSmall
	}
	addIconWants(menu, atlas.Wants()) // packwants.go: made for the next conversion
	addPicWants(menu, atlas.PicWants())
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
	// The text area is the width less 4 pixels each side; one more for the last glyph's spacing,
	// and room for unifont symbols the client draws wider than measured (a line that does not fit
	// wraps and tears the screen apart).
	text.IntTag(w, "width", int32(min(1024, c.Width+9+drawnSlack)))
	w.Byte(text.TagEnd)
	text.Key(w, text.TagCompound, "action")
	closeLabel := "gui.done"
	if data.Custom != nil {
		closeLabel = "gui.cancel" // a custom form is sent with its own submit button; this one closes it
	}
	writeButton(w, text.Translatable(closeLabel), int32(id), -2) // closes the action compound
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
	case javapack.HitElement:
		p.drawnElement(h)
	case javapack.HitSubmit:
		if d.npc {
			return
		}
		p.answerDrawnCustom(f)
		p.closeDrawnSoon()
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
		p.closeDrawnSoon()
	}
}

func (p *Player) redrawDrawn() bool {
	jp := p.packFor()
	if jp == nil || jp.res == nil || jp.res.Draw == nil {
		return false
	}
	if _, ok := p.win.forms.open[p.drawn.form]; !ok && !p.drawn.npc {
		return false
	}
	npc := p.drawn.npc
	ok := p.drawForm(p.drawn.form, p.drawn.data, jp.res.Draw)
	p.drawn.npc = npc
	return ok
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
	data := &javapack.DrawData{NPC: true, Title: n.title, Body: n.body, Small: p.menuSmallNow(),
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

// customElements are a custom form's elements with their first values, for its drawn screen.
func customElements(bf *bedrockForm) []javapack.FormElementIn {
	var elems []formElement
	_ = json.Unmarshal(bf.Content, &elems)
	out := make([]javapack.FormElementIn, len(elems))
	for i, e := range elems {
		in := javapack.FormElementIn{Type: e.Type, Text: string(e.Text), Placeholder: string(e.Placeholder),
			Min: e.Min, Max: e.Max, Step: e.Step}
		opts := e.Options
		if e.Type == "step_slider" {
			opts = e.Steps
		}
		for _, o := range opts {
			in.Options = append(in.Options, string(o))
		}
		switch e.Type {
		case "toggle":
			in.On, _ = e.Default.(bool)
		case "slider":
			in.Value = e.Min
			if d, ok := e.Default.(float64); ok {
				in.Value = d
			}
		case "dropdown", "step_slider":
			d, _ := e.Default.(float64)
			in.Index = max(0, min(len(in.Options)-1, int(d)))
		case "input":
			in.Input, _ = e.Default.(string)
		case "multiselect":
			in.Selected = make([]bool, len(in.Options))
		}
		out[i] = in
	}
	return out
}

// drawnElement is a click on a custom form's element: its value changes and the screen is
// drawn again, or its text dialog opens. p.mu is held.
func (p *Player) drawnElement(h javapack.DrawHit) {
	d := &p.drawn
	if d.data == nil || h.Arg < 0 || h.Arg >= len(d.data.Custom) {
		return
	}
	e := &d.data.Custom[h.Arg]
	switch h.Key {
	case "toggle":
		e.On = !e.On
	case "value":
		if e.Type == "step_slider" {
			e.Index = h.Val
		} else {
			e.Value = e.StepValue(h.Val)
		}
	case "open":
		if d.data.Open == h.Arg+1 {
			d.data.Open = 0
			break
		}
		d.data.Open = h.Arg + 1
		if p.redrawDrawn() {
			return
		}
		// The list cannot be drawn: the dropdown takes its next option instead.
		d.data.Open = 0
		if e.Type == "dropdown" && len(e.Options) > 0 {
			e.Index = (e.Index + 1) % len(e.Options)
		}
	case "pick":
		e.Index = h.Val
		d.data.Open = 0
	case "multi":
		if h.Val >= 0 && h.Val < len(e.Selected) {
			e.Selected[h.Val] = !e.Selected[h.Val]
		}
	case "text":
		p.askDrawnText(h.Arg)
		return
	}
	p.redrawDrawn()
}

// askDrawnText opens a small dialog with one text field for element i of the drawn custom
// form, its text now in it; Done or Cancel come back to the drawn form (formClicked).
func (p *Player) askDrawnText(i int) {
	d := &p.drawn
	e := &d.data.Custom[i]
	id := int32(d.form)
	w := p.pk()
	w.VarInt(0) // a dialog given inline
	w.Byte(text.TagCompound)
	text.StringTag(w, "type", "minecraft:multi_action")
	title := bedrockText(d.data.Title)
	text.ComponentTag(w, "title", &title)
	text.BoolTag(w, "pause", false)
	text.StringTag(w, "after_action", "close")
	if e.Placeholder != "" && e.Input == "" {
		writeBody(w, []string{"§7" + e.Placeholder})
	}
	text.ListStart(w, "inputs", text.TagCompound, 1)
	text.StringTag(w, "key", "t")
	text.StringTag(w, "type", "minecraft:text")
	label := bedrockText(e.Text)
	text.ComponentTag(w, "label", &label)
	text.StringTag(w, "initial", e.Input)
	text.IntTag(w, "max_length", int32(max(256, len(e.Input))))
	text.IntTag(w, "width", 300)
	w.Byte(text.TagEnd)
	text.ListStart(w, "actions", text.TagCompound, 1)
	writeButton(w, text.Translatable("gui.done"), id, drawnTextDone)
	text.IntTag(w, "columns", 1)
	text.Key(w, text.TagCompound, "exit_action")
	writeButton(w, text.Translatable("gui.cancel"), id, drawnTextCancel)
	w.Byte(text.TagEnd)
	p.send(latest.ClientboundPlayShowDialog, w)
	d.text = i + 1
}

// drawnTextAnswered is the text dialog's Done (with the field's text) or Cancel. p.mu is held.
func (p *Player) drawnTextAnswered(fid uint32, button int32, vals map[string]any) bool {
	d := &p.drawn
	if !d.shown || d.form != fid || d.text == 0 || d.data == nil || d.text > len(d.data.Custom) {
		return false
	}
	if s, ok := vals["t"].(string); ok && button == drawnTextDone {
		d.data.Custom[d.text-1].Input = s
	}
	d.text = 0
	p.redrawDrawn()
	return true
}

// answerDrawnCustom answers a drawn custom form with its elements' values, in their order.
func (p *Player) answerDrawnCustom(fid uint32) {
	fs := &p.win.forms
	f, ok := fs.open[fid]
	if !ok || p.rem == nil || p.drawn.data == nil {
		return
	}
	delete(fs.open, fid)
	resp, err := formResponse(f, -1, customValues(p.drawn.data.Custom))
	if err != nil || resp == nil {
		p.log.Debug("drawn form response", "err", err)
		p.Write(&packet.ModalFormResponse{FormID: fid, CancelReason: protocol.Option[uint8](packet.ModalFormCancelReasonUserClosed)})
		return
	}
	p.log.Debug("form answered", "id", fid, "response", string(resp))
	p.Write(&packet.ModalFormResponse{FormID: fid, ResponseData: protocol.Option(resp)})
}

// customValues are a drawn custom form's values as a dialog's inputs give them (formResponse).
func customValues(es []javapack.FormElementIn) map[string]any {
	vals := map[string]any{}
	for i, e := range es {
		k := "e" + strconv.Itoa(i)
		switch e.Type {
		case "input":
			vals[k] = e.Input
		case "toggle":
			vals[k] = int8(0)
			if e.On {
				vals[k] = int8(1)
			}
		case "slider":
			vals[k] = float32(e.Value)
		case "dropdown", "step_slider":
			vals[k] = strconv.Itoa(e.Index)
		}
	}
	return vals
}

// dumpForm writes a drawn form as a sample of the drawn-screen preview test
// (javapack TestDrawScreensPreview) into the folder of option form_dump, one per title.
func dumpForm(d *javapack.DrawData) {
	dir := option("form_dump", "")
	if dir == "" || d == nil {
		return
	}
	type button struct{ Text, Image string }
	s := struct {
		Title, Body string
		Buttons     []button
		Elements    []javapack.FormElementIn
	}{Title: d.Title, Body: d.Body, Elements: d.Custom}
	for _, b := range d.Buttons {
		s.Buttons = append(s.Buttons, button{b.Text, b.Image})
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return
	}
	h := sha1.Sum([]byte(d.Title))
	sub := filepath.Join(dir, hex.EncodeToString(h[:4]))
	if os.MkdirAll(sub, 0o755) == nil {
		_ = os.WriteFile(filepath.Join(sub, "sample.json"), b, 0o644)
	}
}

// closeDrawnSoon closes the clicked screen once the server has handled the answer without
// showing another form. The answer is followed by a NetworkStackLatency: the server answers it
// after the packets it read before it, so a form the click opened (a script's next form) comes
// first and replaces the screen in place (drawForm); when the answer comes the screen closes at
// once, a round trip after the click instead of a fixed wait (drawnCloseMax at most). Servers
// that do not answer them get 3 ticks and the round trip (drawnCloseAfter). A click sound plays at once, as on Bedrock. p.mu is held.
func (p *Player) closeDrawnSoon() {
	d := &p.drawn
	seq := d.seq
	d.shown = false
	d.wait = -1
	p.sendSoundEntity("ui.button.click", 0, SelfEntityID, 0.25, 1)
	if p.rem != nil && p.ping.nslOK {
		d.wait = rand.Int64N(1<<40) + 1
		p.rem.write(&packet.NetworkStackLatency{Timestamp: d.wait, NeedsResponse: true})
	}
	wait := drawnCloseMax
	if d.wait < 0 {
		rtt, ok := p.ping.median()
		if !ok && p.rem != nil {
			rtt = connRTT(p.rem.conn)
		}
		wait = min(drawnCloseMax, drawnCloseAfter+rtt)
	}
	p.after(wait, "drawn form close", func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.closeDrawnNow(seq)
	})
}

// closeDrawnNow closes the clicked screen when no form came since (seq). p.mu is held.
func (p *Player) closeDrawnNow(seq uint64) {
	if p.drawn.seq == seq && p.drawn.wait != 0 && !p.drawn.shown {
		p.drawn.wait = 0
		p.send(latest.ClientboundPlayClearDialog, p.pk())
	}
}

func init() {
	OnBedrock(packet.IDNetworkStackLatency, func(p *Player, pk *packet.NetworkStackLatency) {
		w := p.drawn.wait
		if pk.NeedsResponse || w <= 0 {
			return
		}
		if t := pk.Timestamp; t == w || t == w*1000 || t == w/1000 {
			p.log.Debug("drawn form: the server handled the click", "seq", p.drawn.seq)
			p.closeDrawnNow(p.drawn.seq)
		}
	})
}
