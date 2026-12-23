package bridge

import (
	"testing"

	"github.com/ezchr/go-mcjava/version"
	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// TestTextShape: a text shape is a text display; sent again it stays, changed it is replaced, and
// an entry without a type takes it away.
func TestTextShape(t *testing.T) {
	p, take := soundPlayer(t, version.Newest)
	send := func(text string, typ protocol.Optional[uint8]) int {
		take()
		p.dispatchBedrock(&packet.PrimitiveShapes{Shapes: []protocol.PrimitiveShape{{NetworkID: 7, Type: typ,
			Location: protocol.Option(mgl32.Vec3{1, 2, 3}), ExtraShapeData: &protocol.TextShape{Text: text}}}})
		return len(take())
	}
	is := protocol.Option(uint8(protocol.PrimitiveShapeText))
	if send("Lobby", is) == 0 || p.ents.shown[shapeRID|7] == nil || p.ents.shown[shapeRID|7].java != "minecraft:text_display" {
		t.Fatal("not shown")
	}
	if n := send("Lobby", is); n != 0 {
		t.Fatalf("sent again: %d packets", n)
	}
	if send("Shop", is) == 0 || p.ents.shown[shapeRID|7].meta[protocol.EntityDataKeyName] != "Shop" {
		t.Fatal("not changed")
	}
	if send("", protocol.Optional[uint8]{}) == 0 || p.ents.shown[shapeRID|7] != nil {
		t.Fatal("not removed")
	}
}
