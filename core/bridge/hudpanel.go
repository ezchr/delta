package bridge

import (
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/ezchr/delta/bedrockpack/javapack"

	"github.com/ezchr/go-mcjava/latest"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// HUD panels: a pack can make a sidebar (or any panel of text) of the title. The server sends
// "sb:§lMy Server\nMoney: 5" as a title, the pack never shows the title and writes what follows
// the marker in a panel of its own, kept until the next such title (javapack/hud.go finds those
// markers). Lines that are packed layout data (readable.go) are shown as their readable fields or
// left out. Where the pack's HUD can be drawn, the overlay draws the panel where the pack has it
// (hudoverlay.go) and none of this is used. Otherwise the panel is the sidebar: an objective of the
// bridge's own (hudObjective) whose title is the panel's first line and whose lines are the others,
// with a blank number, in order. Several panels follow each other by marker with an empty line
// between them.
//
// A sidebar of the server's own and a side panel share the Java sidebar. While both are there
// the slot shows hudObjective, not the server's objective: its title is the server objective's,
// its first lines are the server objective's lines in the server's order (the texts and numbers
// the client would show for them), then an empty line and the panel's lines, the panel's title
// first. Java shows fifteen lines: the server's go first and the panel is cut. The server's
// objective is kept up to date on the client all the while (scoreboard.go), only not displayed,
// and gets the slot back when the panel goes. scoreboard.go calls sidebarChanged whenever the
// server's sidebar changes (a score set or reset, another or no objective in the slot, the
// objective removed, a name that became known); only the lines that differ are sent.

const (
	hudObjective = "delta_hud"
	hudMaxLines  = 15 // the most lines a Java sidebar shows
)

// hudLine is a line of the sidebar: its text and the number shown after it ("": none).
type hudLine struct {
	text, num string
}

type hudPanelState struct {
	panels map[string][]string // the lines of each panel marker's last title
	// expire is the ticks left of a panel that is gone when Bedrock's text would be
	// (hudslot.go); a panel not in it stays until the server replaces it.
	expire map[string]int
	// titleTicks is how long the server has a title shown (SetDurations), 0: Bedrock's own.
	titleTicks int

	// The sidebar: hudObjective as the client has it.
	on    bool      // the objective is made and in the sidebar
	title string    // its title
	sent  []hudLine // its lines (holders hudHolder(0..len-1))
}

func hudHolder(i int) string { return "delta_hud_" + strconv.Itoa(i) }

// setHudPanel shows the text of a title with a panel marker (the marker cut out).
func (p *Player) setHudPanel(marker, t string) {
	st := &p.hudPanel
	if st.panels == nil {
		st.panels = map[string][]string{}
	}
	if lines := panelLines(t); len(lines) > 0 {
		st.panels[marker] = lines
	} else {
		delete(st.panels, marker)
	}
	p.drawHudPanel()
}

// panelLines is a panel's text as sidebar lines: its readable lines, without empty lines at the
// start and the end.
func panelLines(t string) []string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(t, "\r", ""), "\n") {
		packed := looksPacked(l)
		l = readableText(l)
		if (packed && l == "") || strings.Contains(stripColours(l), "textures/") {
			continue // layout data with nothing to read
		}
		out = append(out, l)
	}
	blank := func(s string) bool { return strings.TrimSpace(stripColours(s)) == "" }
	for len(out) > 0 && blank(out[0]) {
		out = out[1:]
	}
	for len(out) > 0 && blank(out[len(out)-1]) {
		out = out[:len(out)-1]
	}
	return out
}

// serverSidebar is the objective the server shows in the sidebar (nil: none) and its name.
func (p *Player) serverSidebar() (string, *objective) {
	if p.sb == nil {
		return "", nil
	}
	for name, o := range p.sb.objectives {
		if o.slots[1] {
			return name, o
		}
	}
	return "", nil
}

// panelText is the lines of the panels, one after the other by marker with sep between two.
func (p *Player) panelText(sep []string) []string {
	st := &p.hudPanel
	markers := make([]string, 0, len(st.panels))
	ov := p.hudOverlayOrComing()
	for m := range st.panels {
		if !p.overlayDrawsPanel(ov, m) {
			markers = append(markers, m)
		}
	}
	sort.Strings(markers)
	var all []string
	for i, m := range markers {
		if i > 0 {
			all = append(all, sep...)
		}
		all = append(all, st.panels[m]...)
	}
	return all
}

// drawHudPanel shows the panels as they are now.
func (p *Player) drawHudPanel() {
	p.drawHudSidebar(false)
}

// sidebarChanged is called when the server's own sidebar changed: display, another objective or
// none in the sidebar slot (the client was told to show that); else a line of it.
func (p *Player) sidebarChanged(display bool) {
	if p.sidebarHeld() {
		p.sideDraw.mark(display)
		return
	}
	if len(p.hudPanel.panels) == 0 && !p.hudPanel.on {
		return
	}
	p.drawHudSidebar(display)
}

// serverLines are the lines of the server's objective name as a sidebar shows them, top to
// bottom: by score (descending, or ascending for an objective sorted so), equal scores by
// holder as the client orders them. A text line (a fake player) has no number.
func (sb *scoreboard) serverLines(name string, ascending bool) []hudLine {
	es := sb.ordered(name, ascending)
	lines := make([]hudLine, 0, len(es))
	for _, se := range es {
		l := hudLine{text: se.shown}
		if se.holder == "" {
			l.text = se.e.DisplayName // not sent yet
		}
		if se.e.IdentityType != protocol.ScoreboardIdentityFakePlayer {
			l.num = strconv.Itoa(int(se.e.Score))
		}
		lines = append(lines, l)
	}
	return lines
}

// ordered are the entries of the server's objective name in the order its lines are shown.
func (sb *scoreboard) ordered(name string, ascending bool) []*scoreEntry {
	var es []*scoreEntry
	for _, se := range sb.entries {
		if se.e.ObjectiveName == name {
			es = append(es, se)
		}
	}
	sort.Slice(es, func(i, j int) bool {
		a, b := es[i], es[j]
		if a.e.Score != b.e.Score {
			return (a.e.Score < b.e.Score) == ascending
		}
		if c := strings.Compare(strings.ToLower(a.holder), strings.ToLower(b.holder)); c != 0 {
			return c < 0
		}
		return a.e.EntryID < b.e.EntryID
	})
	return es
}

// mergeSidebar is the server's lines with a panel's below them: the server's first (the first
// hudMaxLines of them), then an empty line and the panel's lines, as many as still fit. A panel
// that would only be the empty line is left out.
func mergeSidebar(server []hudLine, board []string) []hudLine {
	out := slices.Clone(server[:min(len(server), hudMaxLines)])
	if len(board) == 0 || len(out)+2 > hudMaxLines {
		return out
	}
	out = append(out, hudLine{})
	for _, l := range board {
		if len(out) == hudMaxLines {
			break
		}
		out = append(out, hudLine{text: l})
	}
	return out
}

// hudSidebar is what hudObjective shows now: its title and lines; ok false when there is no side
// panel (the slot is the server's alone).
func (p *Player) hudSidebar() (title string, lines []hudLine, ok bool) {
	board := p.panelText([]string{""})
	if len(board) == 0 {
		return "", nil, false
	}
	if name, o := p.serverSidebar(); o != nil {
		server := p.sb.serverLines(name, o.ascending)
		for i := range server {
			server[i].text = p.sidebarPlain(server[i].text)
		}
		return p.sidebarPlain(o.title), mergeSidebar(server, board), true
	}
	for _, l := range board[1:min(len(board), 1+hudMaxLines)] {
		lines = append(lines, hudLine{text: l})
	}
	return board[0], lines, true
}

// drawHudSidebar sends the sidebar as the side panels and the server's sidebar have it now.
// display: the client was just told what the sidebar slot shows, so it is told again.
func (p *Player) drawHudSidebar(display bool) {
	if p.sidebarHeld() {
		p.sideDraw.mark(display)
		return
	}
	p.drawHudSidebarNow(display)
}

func (p *Player) drawHudSidebarNow(display bool) {
	st := &p.hudPanel
	title, lines, ok := p.hudSidebar()
	if !ok {
		p.removeHudPanel()
		return
	}
	if !st.on || st.title != title {
		w := p.pk()
		w.String(hudObjective)
		if st.on {
			w.Byte(2) // update
		} else {
			w.Byte(0) // create
		}
		writeText(w, title)
		w.VarInt(0)   // integer
		w.Bool(false) // default number format
		p.send(latest.ClientboundPlaySetObjective, w)
		display = display || !st.on
		st.on, st.title = true, title
	}
	if display {
		p.sendDisplayObjective(1, hudObjective)
	}
	for i, l := range lines {
		if i < len(st.sent) && st.sent[i] == l {
			continue
		}
		w := p.pk()
		w.String(hudHolder(i))
		w.String(hudObjective)
		w.VarInt(int32(hudMaxLines - i)) // the sidebar is in descending order
		w.Bool(true)
		writeText(w, l.text)
		w.Bool(true)
		if l.num == "" {
			w.VarInt(0) // blank: no number
		} else {
			w.VarInt(2) // fixed: the server's number, as the sidebar shows one
			writeText(w, "§c"+l.num)
		}
		p.send(latest.ClientboundPlaySetScore, w)
	}
	for i := len(lines); i < len(st.sent); i++ {
		p.resetScore(hudHolder(i), hudObjective)
	}
	st.sent = lines
}

// removeHudPanel takes the sidebar objective away; the server's own, if it shows one, has the
// sidebar again.
func (p *Player) removeHudPanel() {
	st := &p.hudPanel
	if !st.on {
		return
	}
	w := p.pk()
	w.String(hudObjective)
	w.Byte(1)
	p.send(latest.ClientboundPlaySetObjective, w)
	st.on, st.title, st.sent = false, "", nil
	if name, o := p.serverSidebar(); o != nil {
		p.sendDisplayObjective(1, name)
	}
}

// overlayDrawsPanel reports whether the overlay ov (nil: none) draws the text of the panel marker.
func (p *Player) overlayDrawsPanel(ov *javapack.HudOverlay, marker string) bool {
	if ov == nil {
		return false
	}
	draws := func(kind string) bool {
		d, _ := ov.DrawsText(kind)
		return d
	}
	switch marker {
	case slotTitleMarker:
		return draws(javapack.HudTitle)
	case slotBarMarker:
		return draws(javapack.HudActionbar)
	}
	if ov.Engine {
		return true
	}
	for _, kind := range []string{javapack.HudTitle, javapack.HudSubtitle, javapack.HudActionbar} {
		if strings.Contains(p.hudOv.globals[javapack.HudGlobal(kind)], marker) && draws(kind) {
			return true
		}
	}
	return false
}

// overlayPackAnswered is called when the client has loaded the pack, or will not: the panels its
// overlay draws were kept back until then (hudOverlayOrComing) and are forgotten, or shown.
func (p *Player) overlayPackAnswered() {
	if ov := p.hudOverlay(); ov != nil {
		for m := range p.hudPanel.panels {
			if p.overlayDrawsPanel(ov, m) {
				delete(p.hudPanel.panels, m)
				delete(p.hudPanel.expire, m)
			}
		}
	}
	p.drawHudPanel()
}

// clearHudPanels takes every panel off the screen and forgets them.
func (p *Player) clearHudPanels() {
	p.hudPanel.panels = nil
	p.drawHudPanel()
}

func init() {
	OnTick(slotTick)
	OnReset(func(p *Player, newConn bool) {
		if newConn {
			// Another server: its pack has its own markers.
			p.clearHudPanels()
		}
	})
}
