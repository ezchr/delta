package bridge

import (
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// A Bedrock client announces what it holds in its offhand with a MobEquipment for the offhand
// window, and the server shows that item to the other players only then. The bridge moves items
// into the offhand with item stack requests, which change the server's inventory but announce
// nothing, so Bedrock players never saw a Java player's offhand item. When the server tells the
// bridge the offhand changed (its InventoryContent or InventorySlot for the offhand window), the
// bridge announces it as the client would.
func init() {
	OnBedrock(packet.IDInventoryContent, func(p *Player, pk *packet.InventoryContent) {
		if pk.WindowID == protocol.WindowIDOffHand && len(pk.Content) > 0 {
			p.announceOffhand(pk.Content[0])
		}
	})
	OnBedrock(packet.IDInventorySlot, func(p *Player, pk *packet.InventorySlot) {
		if pk.WindowID == protocol.WindowIDOffHand && pk.Slot == 0 {
			p.announceOffhand(pk.NewItem)
		}
	})
}

// announceOffhand sends the offhand item as a MobEquipment for the offhand window, once per
// change. p.mu is held.
func (p *Player) announceOffhand(it protocol.ItemInstance) {
	if p.rem == nil {
		return
	}
	r := p.rem
	if r.offhandSent && sameOffhand(r.offhandLast, it) {
		return
	}
	r.offhandSent, r.offhandLast = true, it
	p.Write(&packet.MobEquipment{EntityRuntimeID: p.rem.gd.EntityRuntimeID, NewItem: it,
		InventorySlot: 0, HotBarSlot: 0, WindowID: protocol.WindowIDOffHand})
}

func sameOffhand(a, b protocol.ItemInstance) bool {
	return a.StackNetworkID == b.StackNetworkID && a.Stack.NetworkID == b.Stack.NetworkID &&
		a.Stack.Count == b.Stack.Count && a.Stack.MetadataValue == b.Stack.MetadataValue
}
