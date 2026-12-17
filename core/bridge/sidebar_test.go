package bridge

import (
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ezchr/delta/bedrockpack/javapack"

	"github.com/ezchr/go-mcjava/latest"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// sidePack is a converted pack with a sidebar for titles with the marker "side:".
func sidePack(t *testing.T) *javaPack {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "ui"), 0o755)
	os.MkdirAll(filepath.Join(dir, "textures"), 0o755)
	os.WriteFile(filepath.Join(dir, "ui/hud_screen.json"), []byte(`{"namespace":"hud",
	 "s":{"type":"image","texture":"textures/box","size":[100,50],"anchor_from":"right_middle","anchor_to":"right_middle",
	  "bindings":[{"binding_name":"#objective_sidebar_name"},{"binding_type":"view","source_property_name":"(not ((#objective_sidebar_name - 'side:') = #objective_sidebar_name))","target_property_name":"#visible"}],
	  "controls":[{"rows":{"type":"stack_panel","size":["100%",30],"collection_name":"scoreboard_players","controls":[
	   {"a":{"type":"label","collection_index":0,"size":["100%",10],"text":"#player_name_sidebar","bindings":[{"binding_name":"#player_name_sidebar","binding_type":"collection","binding_collection_name":"scoreboard_players"}]}},
	   {"b":{"type":"label","collection_index":1,"size":["100%",10],"text":"#player_name_sidebar","bindings":[{"binding_name":"#player_name_sidebar","binding_type":"collection","binding_collection_name":"scoreboard_players"}]}}]}}]},
	 "root_panel":{"modifications":[{"array_name":"controls","operation":"insert_back","value":[{"s@hud.s":{}}]}]}}`), 0o644)
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := 0; i < 4; i++ {
		img.SetNRGBA(i%2, i/2, color.NRGBA{40, 30, 20, 255})
	}
	f, _ := os.Create(filepath.Join(dir, "textures/box.png"))
	png.Encode(f, img)
	f.Close()
	src, err := javapack.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	res, err := javapack.Convert(&javapack.Input{Packs: []*javapack.Source{src}, DrawScreens: true})
	if err != nil || res.Side == nil {
		t.Fatal("no sidebar", err)
	}
	return &javaPack{packBuild: &packBuild{res: res, sha: res.SHA1}}
}

// TestDrawnSidebar: the pack's sidebar is the only one displayed while it can be drawn, changes
// send only what differs, and the server's own has the slot back otherwise, without the marker.
func TestDrawnSidebar(t *testing.T) {
	p, take := hudPlayer()
	p.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	jp := sidePack(t)
	p.rem = &Remote{jpack: jp}
	p.packs.sent, p.packs.status = jp, packLoaded
	p.sideMarkers = jp.res.SideMarkers
	sidebarTick(p)
	take()

	show := func(title string, lines ...string) {
		p.setDisplayObjective(&packet.SetDisplayObjective{DisplaySlot: packet.ScoreboardSlotSidebar, ObjectiveName: "obj",
			DisplayName: title, CriteriaName: "dummy", SortOrder: packet.ScoreboardSortOrderAscending})
		var es []protocol.ScoreboardEntry
		for i, l := range lines {
			es = append(es, fakeLine(int64(i+1), "obj", l, int32(i)))
		}
		p.setScore(&packet.SetScore{Entries: es})
	}
	// drawn counts the packets of the drawn objective.
	drawn := func(out []outPacket) (n int) {
		for _, pk := range out {
			if strings.Contains(string(pk.w.B), sideObjective) {
				n++
			}
		}
		return n
	}

	show("side:Title", "Money: 5", "Gems: 2")
	if out := take(); sidebarShown(out) != "-" {
		t.Errorf("before the tick the sidebar shows %q", sidebarShown(out))
	} else {
		for _, pk := range out {
			if strings.Contains(string(pk.w.B), "side:") {
				t.Error("the plain sidebar has the marker")
			}
		}
	}
	sidebarTick(p)
	if out := take(); sidebarShown(out) != sideObjective || count(out, latest.ClientboundPlayBundleDelimiter) != 2 {
		t.Fatalf("the sidebar shows %q", sidebarShown(out))
	}
	sidebarTick(p)
	if out := take(); len(out) != 0 {
		t.Errorf("nothing changed, %d packets", len(out))
	}

	// The server sends it all again with one line changed, as Dragonfly does.
	p.removeObjective("obj")
	show("side:Title", "Money: 6", "Gems: 2")
	sidebarTick(p)
	if out := take(); drawn(out) != 1 || sidebarShown(out) != "-" {
		t.Errorf("one changed line: %d packets of the drawn sidebar, shows %q", drawn(out), sidebarShown(out))
	}

	// A title without the marker: the pack shows nothing of its own, the server's has the slot.
	show("Title", "Money: 6", "Gems: 2")
	sidebarTick(p)
	if out := take(); sidebarShown(out) != "obj" || p.sideDraw.on {
		t.Errorf("plain: the sidebar shows %q", sidebarShown(out))
	}

	// A panel made of titles beside it: the plain merged one.
	show("side:Title", "Money: 6", "Gems: 2")
	p.bedrockTitle(&packet.SetTitle{ActionType: packet.TitleActionSetTitle, Text: "sb:§lBoard\nKills: 1"})
	sidebarTick(p)
	if out := take(); sidebarShown(out) != hudObjective || p.hudPanel.title != "Title" {
		t.Errorf("with a panel: the sidebar shows %q, title %q", sidebarShown(out), p.hudPanel.title)
	}
	p.bedrockTitle(&packet.SetTitle{ActionType: packet.TitleActionSetTitle, Text: "sb:"})
	sidebarTick(p)
	if out := take(); sidebarShown(out) != sideObjective || p.hudPanel.on {
		t.Errorf("the panel gone: the sidebar shows %q", sidebarShown(out))
	}

	// The client drops the pack: the plain one.
	p.packs.failed = true
	sidebarTick(p)
	if out := take(); sidebarShown(out) != "obj" {
		t.Errorf("without the pack: the sidebar shows %q", sidebarShown(out))
	}
	p.packs.failed = false
	sidebarTick(p)
	take()

	// The server takes its sidebar away.
	p.removeObjective("obj")
	sidebarTick(p)
	if out := take(); p.sideDraw.on || sidebarShown(out) != "" || drawn(out) != 1 {
		t.Errorf("removed: the sidebar shows %q", sidebarShown(out))
	}
}
