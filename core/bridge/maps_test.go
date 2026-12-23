package bridge

import (
	"image/color"
	"testing"

	jitem "github.com/ezchr/go-mcjava/item"
	"github.com/ezchr/go-mcjava/version"
	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// TestMapPicture: a map's picture and the item that shows it have the same Java number, another map has
// another, and a server's maps do not get the numbers of the server before.
func TestMapPicture(t *testing.T) {
	p, take := soundPlayer(t, version.Newest)
	take()
	px := make([]color.RGBA, mapSide*mapSide)
	for i := range px {
		px[i] = color.RGBA{255, 0, 0, 255}
	}
	side := protocol.Option(int32(mapSide))
	pk := &packet.ClientBoundMapItemData{MapID: -77, Width: side, Height: side, Pixels: protocol.Option(px)}
	p.dispatchBedrock(pk)
	out := take()
	if len(out) != 1 {
		t.Fatalf("%d packets for a picture", len(out))
	}
	// The pixels as gophertunnel read them (B and R changed round): water, not fire.
	if b := out[0].w.B; b[len(b)-1]/4 != 12 {
		t.Fatal("blue came out as", b[len(b)-1])
	}
	js := jitem.Stack{ID: javaFilledMap(), Count: 1}
	p.mapItem(map[string]any{"map_uuid": int64(-77)}, &js)
	if len(js.Raw) != 1 || js.Raw[0].Type != jitem.CompMapId || len(js.Raw[0].Data) != 1 || js.Raw[0].Data[0] != 1 {
		t.Fatalf("map item: %+v", js.Raw)
	}
	if n, known := p.javaMap(5); known || n != 2 {
		t.Fatal("second map:", n, known)
	}
	p.maps.ids = nil // another server
	if n, _ := p.javaMap(-77); n != 3 {
		t.Fatal("number given twice:", n)
	}
	pk.Pixels = protocol.Option(px[:10])
	p.dispatchBedrock(pk)
	if len(take()) != 0 {
		t.Fatal("a picture of the wrong size was sent")
	}
	if c := javaMapColour(color.RGBA{255, 0, 0, 255}); c != 4*4+2 {
		t.Fatal("red:", c)
	}
	if c := javaMapColour(color.RGBA{}); c != 0 {
		t.Fatal("see-through:", c)
	}
}

func TestSkinXUID(t *testing.T) {
	for in, want := range map[string]string{"a.b.xuid.2535400000000000": "2535400000000000", "a.xuid.": "", "a.xuid.12x": "", "plain": ""} {
		if got := skinXUID(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// TestVirtualContainer: the window shows with its size, title and items; the server's close request
// closes it and is answered, one for another session is not.
func TestVirtualContainer(t *testing.T) {
	p, take := soundPlayer(t, version.Newest)
	if p.win == nil {
		p.win = newWindows(p)
	}
	take()
	p.dispatchBedrock(&packet.VirtualContainerOpen{WindowID: 9, SessionID: 1 << 60, Title: "Menu", Content: make([]protocol.ItemInstance, 54)})
	c := p.win.cur
	if c == nil || !c.shown || c.menu != "generic_9x6" || len(c.slots) != 54 || c.slots[53] != (slotKey{protocol.ContainerVirtualContainer, 53}) {
		t.Fatalf("not shown: %+v", c)
	}
	if got := p.win.windowTitle(c); got != "Menu" {
		t.Fatal("title:", got)
	}
	p.dispatchBedrock(&packet.VirtualContainerClose{SessionID: 3})
	if p.win.cur != c {
		t.Fatal("closed for another session")
	}
	p.dispatchBedrock(&packet.VirtualContainerClose{SessionID: 1 << 60})
	if p.win.cur != nil {
		t.Fatal("not closed")
	}
}

// TestNPCSkin: an NPC that wears a player's skin gets that player's signed skin looked up; a player keeps
// their own XUID.
func TestNPCSkin(t *testing.T) {
	p, _ := soundPlayer(t, version.Newest)
	npc, pl := protocol.PlayerListEntry{UUID: uuid.New(), Username: "a"}, protocol.PlayerListEntry{UUID: uuid.New(), Username: "b", XUID: "2535"}
	p.rem.conn = &minecraft.Conn{}
	npc.Skin.SkinID, pl.Skin.SkinID = "x.xuid.77", "x.xuid.78"
	p.dispatchBedrock(&packet.PlayerList{Entries: []protocol.PlayerListEntry{npc, pl}})
	if a, b := p.ents.tab[p.ents.javaUUIDs[npc.UUID]], p.ents.tab[p.ents.javaUUIDs[pl.UUID]]; a == nil || b == nil || a.xuid != "77" || b.xuid != "2535" {
		t.Fatalf("%+v %+v", a, b)
	}
}
