package bridge

import (
	"image/color"

	"delta/core/internal/javamap"

	jitem "github.com/ezchr/go-mcjava/item"
	"github.com/ezchr/go-mcjava/latest"
	"github.com/ezchr/go-mcjava/wire"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// Maps: a Bedrock map is named by a 64-bit id in its item's NBT and has free colours; a Java map by a
// small number in its item's map_id component, with colours from a fixed table. Pictures are passed on as
// they come, each pixel as the nearest Java colour; a map seen first in an item is asked for, as a
// Bedrock client does. Markers on maps are not shown.

// mapState is the maps of a player's Java client.
type mapState struct {
	ids  map[int64]int32 // the current server's maps
	last int32           // the last Java map number given; never given twice, the client keeps the pictures
}

const mapSide = 128

func init() {
	OnReset(func(p *Player, newConn bool) {
		if newConn {
			p.maps.ids = nil
		}
	})
	OnBedrock(packet.IDClientBoundMapItemData, (*Player).mapData)
}

// javaMap is the Java number of a map, and whether the client was given it before.
func (p *Player) javaMap(id int64) (n int32, known bool) {
	if n, ok := p.maps.ids[id]; ok {
		return n, true
	}
	if p.maps.ids == nil {
		p.maps.ids = map[int64]int32{}
	}
	p.maps.last++
	p.maps.ids[id] = p.maps.last
	return p.maps.last, false
}

// mapItem makes js show the map its Bedrock item's NBT names.
func (p *Player) mapItem(nbt map[string]any, js *jitem.Stack) {
	id, ok := nbt["map_uuid"].(int64)
	if !ok || js.ID != javaFilledMap() {
		return
	}
	n, known := p.javaMap(id)
	if !known {
		p.Write(&packet.MapInfoRequest{MapID: id})
	}
	js.Raw = append(js.Raw, jitem.RawComponent{Type: jitem.CompMapId, Data: wire.AppendVarInt(nil, n)})
}

func javaFilledMap() int32 {
	id, _ := javamap.ItemID("minecraft:filled_map", 0)
	return id
}

// mapData passes a map's new picture, or a part of it, on.
func (p *Player) mapData(pk *packet.ClientBoundMapItemData) {
	pixels, ok := pk.Pixels.Value()
	wide, _ := pk.Width.Value()
	high, _ := pk.Height.Value()
	x, _ := pk.XOffset.Value()
	y, _ := pk.YOffset.Value()
	if !ok || wide <= 0 || high <= 0 || x < 0 || y < 0 || x+wide > mapSide || y+high > mapSide || len(pixels) != int(wide)*int(high) {
		return
	}
	n, _ := p.javaMap(pk.MapID)
	scale, _ := pk.Scale.Value()
	w := p.pk()
	w.VarInt(n)
	w.Byte(min(scale, 4))
	w.Bool(pk.LockedMap)
	w.Bool(false) // no markers
	w.Byte(byte(wide))
	w.Byte(byte(high))
	w.Byte(byte(x))
	w.Byte(byte(y))
	w.VarInt(int32(len(pixels)))
	near := map[color.RGBA]byte{}
	for _, c := range pixels {
		j, ok := near[c]
		if !ok {
			// gophertunnel reads a map's colours as B G R A; servers send R G B A (seen on BDS 1.26.70: a
			// lapis floor came out orange).
			j = javaMapColour(color.RGBA{c.B, c.G, c.R, c.A})
			near[c] = j
		}
		w.Byte(j)
	}
	p.send(latest.ClientboundPlayMapItemData, w)
}

// javaMapColour is the Java map colour closest to c; a see-through pixel is transparent.
func javaMapColour(c color.RGBA) byte {
	if c.A < 0x80 {
		return 0
	}
	best, bestD := byte(0), -1
	for id := 1; id < len(mapBaseColours); id++ {
		base := mapBaseColours[id]
		if base == [3]uint8{} {
			continue
		}
		for shade, mul := range [4]int{180, 220, 255, 135} {
			dr, dg, db := int(base[0])*mul/255-int(c.R), int(base[1])*mul/255-int(c.G), int(base[2])*mul/255-int(c.B)
			// Plain distance: weighting green more picks terracotta (brownish) for black.
			if d := dr*dr + dg*dg + db*db; bestD < 0 || d < bestD {
				best, bestD = byte(id*4+shade), d
			}
		}
	}
	return best
}
