package bridge

import (
	"reflect"
	"strconv"
	"testing"

	"github.com/ezchr/go-mcjava/latest"
	"github.com/ezchr/go-mcjava/version"
	"github.com/ezchr/go-mcjava/wire"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// hudPlayer is a player on a fake connection whose Java packets the test takes, on a server
// whose pack has a sidebar (sb:), a top bar (tb:) and a bottom bar (ab:) made of titles.
func hudPlayer() (*Player, func() []outPacket) {
	p := &Player{}
	p.java = &JavaConn{ver: version.Newest, wake: make(chan struct{}, 1), closed: make(chan struct{})}
	p.java.writers.New = func() any { return &wire.Writer{} }
	p.ents = newEntities(p)
	p.hudMarkers = []string{"ab:", "sb:", "tb:"}
	p.hudPanels = p.hudMarkers
	take := func() []outPacket {
		p.java.outMu.Lock()
		defer p.java.outMu.Unlock()
		out := p.java.out
		p.java.out = nil
		return out
	}
	return p, take
}

// sidebarShown is the objective the client was last told the sidebar shows ("-": not told).
func sidebarShown(out []outPacket) string {
	shown := "-"
	for _, pk := range out {
		if pk.id != latest.ClientboundPlaySetDisplayObjective {
			continue
		}
		r := wire.NewReader(pk.w.B)
		if r.VarInt() == 1 {
			shown = r.String(32767)
		}
	}
	return shown
}

func count(out []outPacket, id int32) int {
	n := 0
	for _, pk := range out {
		if pk.id == id {
			n++
		}
	}
	return n
}

func textLines(texts ...string) []hudLine {
	out := make([]hudLine, len(texts))
	for i, t := range texts {
		out[i] = hudLine{text: t}
	}
	return out
}

func fakeLine(id int64, objective, text string, score int32) protocol.ScoreboardEntry {
	return protocol.ScoreboardEntry{EntryID: id, ObjectiveName: objective, Score: score,
		IdentityType: protocol.ScoreboardIdentityFakePlayer, DisplayName: text}
}

// TestMergeSidebar: the server's lines, an empty line, the panel's; fifteen lines at most, the
// server's first.
func TestMergeSidebar(t *testing.T) {
	server := func(n int) []hudLine {
		out := make([]hudLine, n)
		for i := range out {
			out[i] = hudLine{text: "s" + strconv.Itoa(i)}
		}
		return out
	}
	board := []string{"§lBoard", "Money: 5", "Gems: 2", "Rank: A"}
	got := mergeSidebar(server(2), board)
	if want := textLines("s0", "s1", "", "§lBoard", "Money: 5", "Gems: 2", "Rank: A"); !reflect.DeepEqual(got, want) {
		t.Errorf("merged = %q", got)
	}
	// Twelve of the server's: the empty line and two of the panel's four still fit.
	if got = mergeSidebar(server(12), board); len(got) != 15 || got[11].text != "s11" || got[12].text != "" || got[14].text != "Money: 5" {
		t.Errorf("cut: %q", got)
	}
	// No room for more than the empty line: the server's lines only.
	if got = mergeSidebar(server(14), board); len(got) != 14 {
		t.Errorf("14 server lines: %d lines", len(got))
	}
	if got = mergeSidebar(server(20), board); len(got) != 15 || got[14].text != "s14" {
		t.Errorf("20 server lines: %q", got)
	}
	if got = mergeSidebar(server(3), nil); len(got) != 3 {
		t.Errorf("no panel: %q", got)
	}
}

// TestServerLines: the server's lines in its order: ascending counts up, descending down, equal
// scores as the client orders them; a text line has no number, a player's has the score.
func TestServerLines(t *testing.T) {
	sb := &scoreboard{entries: map[int64]*scoreEntry{}}
	add := func(id int64, text string, score int32) {
		sb.entries[id] = &scoreEntry{e: fakeLine(id, "obj", text, score), holder: "bb" + strconv.FormatInt(id, 36), shown: text}
	}
	add(1, "third", 3)
	add(2, "first", 1)
	add(3, "second", 2)
	add(4, "second too", 2)
	sb.entries[9] = &scoreEntry{e: fakeLine(9, "other", "not this objective", 0), holder: "bb9", shown: "x"}
	sb.entries[5] = &scoreEntry{e: protocol.ScoreboardEntry{EntryID: 5, ObjectiveName: "obj", Score: 7,
		IdentityType: protocol.ScoreboardIdentityPlayer}, holder: "Steve", shown: "Steve"}
	want := []hudLine{{"first", ""}, {"second", ""}, {"second too", ""}, {"third", ""}, {"Steve", "7"}}
	if got := sb.serverLines("obj", true); !reflect.DeepEqual(got, want) {
		t.Errorf("ascending = %q", got)
	}
	want = []hudLine{{"Steve", "7"}, {"third", ""}, {"second", ""}, {"second too", ""}, {"first", ""}}
	if got := sb.serverLines("obj", false); !reflect.DeepEqual(got, want) {
		t.Errorf("descending = %q", got)
	}
}

// TestHudSidebarWithServer: a panel has the sidebar to itself until the server shows an
// objective there; then the sidebar is the server's lines with the panel below, and every
// change of the server's sidebar or of the panel merges again.
func TestHudSidebarWithServer(t *testing.T) {
	p, take := hudPlayer()
	st := &p.hudPanel
	p.bedrockTitle(&packet.SetTitle{ActionType: packet.TitleActionSetTitle, Text: "sb:§lBoard\nMoney: 5\nGems: 2"})
	if !st.on || st.title != "§lBoard" || !reflect.DeepEqual(st.sent, textLines("Money: 5", "Gems: 2")) {
		t.Fatalf("alone: %q %q", st.title, st.sent)
	}
	if out := take(); sidebarShown(out) != hudObjective || count(out, latest.ClientboundPlaySetTitleText) != 0 {
		t.Errorf("alone: the sidebar shows %q", sidebarShown(out))
	}

	// The server shows its own sidebar, counting up.
	p.setDisplayObjective(&packet.SetDisplayObjective{DisplaySlot: packet.ScoreboardSlotSidebar, ObjectiveName: "obj",
		DisplayName: "§eServer", CriteriaName: "dummy", SortOrder: packet.ScoreboardSortOrderAscending})
	p.setScore(&packet.SetScore{Entries: []protocol.ScoreboardEntry{
		fakeLine(1, "obj", "Kills: 3", 2), fakeLine(2, "obj", "Online: 9", 1)}})
	want := textLines("Online: 9", "Kills: 3", "", "§lBoard", "Money: 5", "Gems: 2")
	if st.title != "§eServer" || !reflect.DeepEqual(st.sent, want) {
		t.Fatalf("merged: %q %q", st.title, st.sent)
	}
	// The server's objective was put in the slot, and after it the merged one.
	if out := take(); sidebarShown(out) != hudObjective {
		t.Errorf("merged: the sidebar shows %q", sidebarShown(out))
	}

	// A line of the server's changes, one goes and one comes.
	p.setScore(&packet.SetScore{Entries: []protocol.ScoreboardEntry{
		fakeLine(1, "obj", "Kills: 4", 2), fakeLine(3, "obj", "Deaths: 0", 3)}})
	p.setScore(&packet.SetScore{Entries: []protocol.ScoreboardEntry{
		{EntryID: 2, ObjectiveName: "obj", IdentityType: protocol.ScoreboardIdentityRemove}}})
	want = textLines("Kills: 4", "Deaths: 0", "", "§lBoard", "Money: 5", "Gems: 2")
	if !reflect.DeepEqual(st.sent, want) {
		t.Errorf("after scores: %q", st.sent)
	}
	if out := take(); sidebarShown(out) != "-" {
		t.Errorf("a score put %q in the sidebar", sidebarShown(out))
	}

	// The panel changes: only its changed line is sent (to the merged objective).
	p.bedrockTitle(&packet.SetTitle{ActionType: packet.TitleActionSetTitle, Text: "sb:§lBoard\nMoney: 6\nGems: 2"})
	if st.sent[4].text != "Money: 6" {
		t.Errorf("after the panel: %q", st.sent)
	}
	if out := take(); count(out, latest.ClientboundPlaySetScore) != 1 || count(out, latest.ClientboundPlaySetObjective) != 0 {
		t.Errorf("a changed panel line sent %d scores, %d objectives", count(out, latest.ClientboundPlaySetScore), count(out, latest.ClientboundPlaySetObjective))
	}

	// The server sorts the other way.
	p.setDisplayObjective(&packet.SetDisplayObjective{DisplaySlot: packet.ScoreboardSlotSidebar, ObjectiveName: "obj",
		DisplayName: "§eServer 2", CriteriaName: "dummy", SortOrder: packet.ScoreboardSortOrderDescending})
	if st.title != "§eServer 2" || st.sent[0].text != "Deaths: 0" || st.sent[1].text != "Kills: 4" {
		t.Errorf("descending: %q %q", st.title, st.sent)
	}
	if out := take(); sidebarShown(out) != hudObjective {
		t.Errorf("descending: the sidebar shows %q", sidebarShown(out))
	}

	// The panel goes: the server's own objective has the sidebar again.
	p.bedrockTitle(&packet.SetTitle{ActionType: packet.TitleActionSetTitle, Text: "sb:"})
	if st.on {
		t.Error("the panel's objective is still there")
	}
	if out := take(); sidebarShown(out) != "obj" {
		t.Errorf("without a panel the sidebar shows %q", sidebarShown(out))
	}

	// And back; then the server removes its objective: the panel alone.
	p.bedrockTitle(&packet.SetTitle{ActionType: packet.TitleActionSetTitle, Text: "sb:§lBoard\nMoney: 6"})
	if len(st.sent) != 5 {
		t.Errorf("merged again: %q", st.sent)
	}
	p.removeObjective("obj")
	if st.title != "§lBoard" || !reflect.DeepEqual(st.sent, textLines("Money: 6")) {
		t.Errorf("after the objective was removed: %q %q", st.title, st.sent)
	}
	take()

	// A server that clears the slot leaves the panel in it.
	p.setDisplayObjective(&packet.SetDisplayObjective{DisplaySlot: packet.ScoreboardSlotSidebar, ObjectiveName: "obj2", DisplayName: "Two"})
	p.setDisplayObjective(&packet.SetDisplayObjective{DisplaySlot: packet.ScoreboardSlotSidebar, ObjectiveName: ""})
	if out := take(); sidebarShown(out) != hudObjective || st.title != "§lBoard" {
		t.Errorf("cleared slot: the sidebar shows %q, title %q", sidebarShown(out), st.title)
	}
}

// TestHudPanelsAreSidebar: a panel no overlay draws is in the sidebar wherever the pack has it, never
// in boss bars or the action bar, which stay the server's own.
func TestHudPanelsAreSidebar(t *testing.T) {
	p, take := hudPlayer()
	st := &p.hudPanel
	p.bedrockTitle(&packet.SetTitle{ActionType: packet.TitleActionSetTitle, Text: "tb:§dLevel 10\nSecond line"})
	p.bedrockTitle(&packet.SetTitle{ActionType: packet.TitleActionSetTitle, Text: "ab:§aQuest: 3/5"})
	out := take()
	if n := count(out, latest.ClientboundPlayBossEvent) + count(out, latest.ClientboundPlaySetActionBarText); n != 0 {
		t.Errorf("%d boss bar and action bar packets for panels", n)
	}
	if want := textLines("", "§dLevel 10", "Second line"); st.title != "§aQuest: 3/5" || !reflect.DeepEqual(st.sent, want) {
		t.Errorf("sidebar %q %q", st.title, st.sent)
	}
	p.bedrockTitle(&packet.SetTitle{ActionType: packet.TitleActionSetActionBar, Text: "§cYou are in combat"})
	if out := take(); count(out, latest.ClientboundPlaySetActionBarText) != 1 || st.title != "§aQuest: 3/5" {
		t.Errorf("the server's own text: %d action bars, sidebar %q", count(out, latest.ClientboundPlaySetActionBarText), st.title)
	}
	p.clearHudPanels()
	if out := take(); st.on || count(out, latest.ClientboundPlayBossEvent) != 0 {
		t.Error("the panels stay on another server")
	}
}
