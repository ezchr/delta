package bridge

import (
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// A server can have the client draw a text in the world without an entity (PrimitiveShapes, what
// the script API's debug text sends). Java has a text display for it. The other shapes (lines,
// boxes ...) have no Java counterpart and are not shown.

const (
	shapeRID    = uint64(1) << 62 // the shapes' own runtime ids, apart from the server's actors
	shapeTagTop = 0.5             // a name tag stands this far over its actor: a shape's place is the text's
)

func init() {
	OnBedrock(packet.IDPrimitiveShapes, func(p *Player, pk *packet.PrimitiveShapes) {
		for i := range pk.Shapes {
			p.primitiveShape(&pk.Shapes[i])
		}
	})
}

func (p *Player) primitiveShape(s *protocol.PrimitiveShape) {
	rid := shapeRID | s.NetworkID
	text, isText := s.ExtraShapeData.(*protocol.TextShape)
	pos, placed := s.Location.Value()
	// One that goes away by itself is not shown: nothing here would take it off again.
	left, timed := s.TotalTimeLeft.Value()
	if _, ok := s.Type.Value(); !ok || !isText || !placed || text.Text == "" || timed && left > 0 {
		if p.ents.shown[rid] != nil {
			p.removeEntity(rid, false)
		}
		return
	}
	if e := p.ents.shown[rid]; e != nil && e.pos == vec64(pos).Sub(vec64([3]float32{0, shapeTagTop, 0})) &&
		e.meta[protocol.EntityDataKeyName] == text.Text {
		return // sent again as it is
	}
	pos[1] -= shapeTagTop
	p.addTextActor(&packet.AddActor{EntityUniqueID: int64(rid), EntityRuntimeID: rid, EntityType: "delta:text_shape", Position: pos,
		EntityMetadata: protocol.EntityMetadata{
			protocol.EntityDataKeyFlags:             int64(1)<<protocol.EntityDataFlagShowName | int64(1)<<protocol.EntityDataFlagAlwaysShowName,
			protocol.EntityDataKeyName:              text.Text,
			protocol.EntityDataKeyAlwaysShowNameTag: byte(1),
		}})
}
