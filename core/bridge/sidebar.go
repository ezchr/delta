package bridge

import (
	"bytes"
	"strconv"
	"strings"

	"github.com/ezchr/delta/bedrockpack/javapack"

	"github.com/ezchr/go-mcjava/latest"
	"github.com/ezchr/go-mcjava/text"
	"github.com/ezchr/go-mcjava/wire"
)

// Drawn sidebars: when a pack changes how the scoreboard's sidebar looks, Java shows it that way
// (javapack/uidraw_side.go draws it with glyphs inside Java's own sidebar).
//
// The drawn sidebar is an objective of the bridge's own (sideObjective) whose title and lines are
// the glyphs. The server's objective is kept up to date on the client under it as ever
// (scoreboard.go), only not displayed, and has the sidebar back when the drawn one goes: when the
// pack leaves this title the game's sidebar, when something in it cannot be drawn, or while a
// panel made of titles shares the sidebar (hudpanel.go). Only one of them is ever displayed.
//
// What the sidebar shows is settled once a tick: servers that send a change as a removed and a
// new objective with every line again change only the lines that differ.

const sideObjective = "delta_side"

type sidebarState struct {
	held    bool // the pack draws sidebars (at the last tick)
	dirty   bool // something of the sidebar changed since
	display bool // the client has to be told what the sidebar shows

	on    bool     // sideObjective is made and displayed
	title []byte   // its title as sent
	lines [][]byte // its lines as sent
	why   string   // why the last one was not drawn, for the log
}

func (st *sidebarState) mark(display bool) {
	st.dirty = true
	st.display = st.display || display
}

// sideAtlas draws the current pack's sidebar, nil when the pack has none of its own or the client
// did not load it.
func (p *Player) sideAtlas() *javapack.SideAtlas {
	jp := p.packFor()
	if jp == nil || jp.res == nil || jp.res.Side == nil {
		return nil
	}
	if p.packs.sent == nil || p.packs.sent.sha != jp.sha || p.packs.status != packLoaded {
		return nil
	}
	return jp.res.Side
}

// sidebarHeld reports whether the tick says what the sidebar shows.
func (p *Player) sidebarHeld() bool { return p.sideDraw.held }

// sidebarPlain is a text of the plain sidebar without the pack's markers.
func (p *Player) sidebarPlain(s string) string {
	for _, m := range p.sideMarkers {
		s = strings.Replace(s, m, "", 1)
	}
	return s
}

func sidebarTick(p *Player) {
	st := &p.sideDraw
	at := p.sideAtlas()
	if held := at != nil; held != st.held {
		st.held = held
		st.mark(true)
	}
	if !st.dirty {
		return
	}
	display := st.display
	st.dirty, st.display = false, false
	var view *javapack.SideView
	if at != nil {
		if name, o := p.serverSidebar(); o != nil && len(p.panelText(javapack.HudSide, []string{""})) == 0 {
			d := &javapack.SideData{Title: oneLine(o.title)}
			for _, l := range p.sb.sideLines(name, o.ascending) {
				l.Name = oneLine(l.Name)
				d.Lines = append(d.Lines, l)
			}
			var why string
			if view, why = at.View(d); why != st.why {
				st.why = why
				if why != "" && p.log != nil {
					p.log.Info("the pack's sidebar is shown plain", "why", why)
				}
			}
		}
	}
	if view != nil {
		p.drawSidebar(view)
		return
	}
	if st.on {
		p.removeSidebar()
		display = true
	}
	if len(p.hudPanel.panels) > 0 || p.hudPanel.on {
		p.drawHudSidebarNow(display)
		if p.hudPanel.on {
			return
		}
	}
	if display {
		name, _ := p.serverSidebar()
		p.sendDisplayObjective(1, name)
	}
}

// drawSidebar sends what differs from the sidebar the client has, as one change on its screen.
func (p *Player) drawSidebar(v *javapack.SideView) {
	st := &p.sideDraw
	var out []outSide
	add := func(id int32, write func(w *wire.Writer)) {
		out = append(out, outSide{id, write})
	}
	title := runsBytes(v.Title)
	if !st.on || !bytes.Equal(title, st.title) {
		mode := byte(2) // update
		if !st.on {
			mode = 0 // create
		}
		add(latest.ClientboundPlaySetObjective, func(w *wire.Writer) {
			w.String(sideObjective)
			w.Byte(mode)
			w.B = append(w.B, title...)
			w.VarInt(0)  // integer
			w.Bool(true) // a number format: blank
			w.VarInt(0)
		})
		st.title = title
	}
	lines := make([][]byte, len(v.Lines))
	for i, l := range v.Lines {
		lines[i] = runsBytes(l)
		if i < len(st.lines) && bytes.Equal(lines[i], st.lines[i]) {
			continue
		}
		add(latest.ClientboundPlaySetScore, func(w *wire.Writer) {
			w.String(sideHolder(i))
			w.String(sideObjective)
			w.VarInt(int32(javapack.SideMaxLines - i)) // the sidebar is in descending order
			w.Bool(true)
			w.B = append(w.B, lines[i]...)
			w.Bool(true)
			w.VarInt(0) // blank: no number
		})
	}
	for i := len(lines); i < len(st.lines); i++ {
		add(latest.ClientboundPlayResetScore, func(w *wire.Writer) {
			w.String(sideHolder(i))
			w.Bool(true)
			w.String(sideObjective)
		})
	}
	st.lines = lines
	if !st.on {
		add(latest.ClientboundPlaySetDisplayObjective, func(w *wire.Writer) {
			w.VarInt(1)
			w.String(sideObjective)
		})
		st.on = true
	}
	if len(out) > 1 {
		p.send(latest.ClientboundPlayBundleDelimiter, p.pk())
	}
	for _, o := range out {
		w := p.pk()
		o.write(w)
		p.send(o.id, w)
	}
	if len(out) > 1 {
		p.send(latest.ClientboundPlayBundleDelimiter, p.pk())
	}
	if p.hudPanel.on {
		p.removeHudPanel() // it puts the server's objective in the slot
		p.sendDisplayObjective(1, sideObjective)
	}
}

type outSide struct {
	id    int32
	write func(w *wire.Writer)
}

func sideHolder(i int) string { return "delta_side_" + strconv.Itoa(i) }

// removeSidebar takes the drawn sidebar's objective away.
func (p *Player) removeSidebar() {
	st := &p.sideDraw
	if !st.on {
		return
	}
	w := p.pk()
	w.String(sideObjective)
	w.Byte(1)
	p.send(latest.ClientboundPlaySetObjective, w)
	st.on, st.title, st.lines = false, nil, nil
}

// runsBytes is a line's runs as a text component.
func runsBytes(runs []javapack.DrawRun) []byte {
	w := &wire.Writer{}
	w.Byte(text.TagCompound)
	text.StringTag(w, "text", "")
	if len(runs) > 0 {
		text.ListStart(w, "extra", text.TagCompound, len(runs))
		for _, r := range runs {
			text.StringTag(w, "text", r.Text)
			text.StringTag(w, "font", r.Font)
			text.StringTag(w, "color", "#"+hex6(r.Color))
			if r.Bold {
				text.ByteTag(w, "bold", 1)
			}
			if r.Italic {
				text.ByteTag(w, "italic", 1)
			}
			shadow := uint32(0)
			if r.Shadow { // Java's own sidebar has none: a quarter of the colour, as the client's
				shadow = 0xFF000000 | r.Color>>2&0x3F3F3F
			}
			text.IntTag(w, "shadow_color", int32(shadow))
			w.Byte(text.TagEnd)
		}
	}
	w.Byte(text.TagEnd)
	return w.B
}

// sideLines are the lines of the server's objective as a Bedrock sidebar has them: every one
// with its number.
func (sb *scoreboard) sideLines(name string, ascending bool) []javapack.SideLine {
	var out []javapack.SideLine
	for _, l := range sb.ordered(name, ascending) {
		shown := l.shown
		if l.holder == "" {
			shown = l.e.DisplayName // not sent yet
		}
		out = append(out, javapack.SideLine{Name: shown, Score: strconv.Itoa(int(l.e.Score))})
	}
	return out
}

func init() {
	OnTick(sidebarTick)
	OnReset(func(p *Player, newConn bool) {
		if newConn {
			p.removeSidebar()
			p.sideDraw = sidebarState{}
			p.drawHudSidebar(false) // the panels' sidebar, which waited for a tick
		}
	})
}
