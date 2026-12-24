package bridge

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/ezchr/delta/bedrockpack/javapack"

	"github.com/ezchr/go-mcjava/latest"
	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

func TestSlotTextFillerCells(t *testing.T) {
	p := &Player{hudSlots: javapack.HudSlots{ActionBar: true, Strip: []string{"_hud+:"}}}
	cell := func(s string) string { return s + strings.Repeat("[", 100-len([]rune(s))) }
	// Customizable Sidebar's action bar: padding, offsets, background path, the marker, then a
	// cell of 100 per line.
	bar := " " + strings.Repeat("]", 14) + "\n" + strings.Repeat("[", 14) + "§z0000" +
		cell("ui/hud_tip_text_background") + "_hud+:§f" + cell("§6My Server") + cell("Money: 5") + "Kills: 2"
	got := p.slotText(bar)
	if want := "§f§6My Server\nMoney: 5\nKills: 2"; got != want {
		t.Errorf("slotText = %q, want %q", got, want)
	}
	// A title as it is: lines stay lines.
	if got := p.slotText("§lStats\nMoney: 5"); got != "§lStats\nMoney: 5" {
		t.Errorf("plain title = %q", got)
	}
}

// TestSidebarWaitsForPack: a title the pack's overlay draws is not shown as a plain sidebar
// while the client loads the pack; only when it does not take the pack.
func TestSidebarWaitsForPack(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int32
		plain  bool
	}{{"loaded", packLoaded, false}, {"declined", packDeclined, true}, {"failed", packFailedReload, true}} {
		p, take := hudPlayer()
		p.log = slog.New(slog.DiscardHandler)
		p.hudSlots.Title = true
		ov := &javapack.HudOverlay{Elems: []javapack.HudElem{{}}, Draws: []string{javapack.HudTitle}}
		jp := &javaPack{packBuild: &packBuild{}}
		jp.id, jp.sha, jp.res = uuid.New(), "a", &javapack.Result{HudOverlay: ov}
		p.rem = &Remote{jpack: jp}
		title := &packet.SetTitle{ActionType: packet.TitleActionSetTitle, Text: "My Server\nMoney: 5"}
		p.bedrockTitle(title) // before the prompt
		p.packs.sent, p.packs.url, p.packs.pushedAt, p.packs.status = jp, "http://x", time.Now(), -1
		p.bedrockTitle(title)
		p.packStatus(jp.id, packAccepted)
		p.packStatus(jp.id, packDownloaded)
		p.bedrockTitle(title)
		if n := count(take(), latest.ClientboundPlaySetObjective); n != 0 {
			t.Errorf("%s: %d plain sidebars while the pack loads", c.name, n)
		}
		p.packStatus(jp.id, c.status)
		if got := count(take(), latest.ClientboundPlaySetObjective) > 0; got != c.plain {
			t.Errorf("%s: plain sidebar %v, want %v", c.name, got, c.plain)
		}
	}
}
