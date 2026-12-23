package bridge

import (
	"testing"

	"github.com/ezchr/go-mcjava/version"
	"github.com/sandertv/gophertunnel/minecraft/protocol"

	jitem "github.com/ezchr/go-mcjava/item"
)

// TestCreativeShiftClick: a creative shift-click (target slot, then the emptied one) moves the server's own item.
func TestCreativeShiftClick(t *testing.T) {
	p, _ := soundPlayer(t, version.Newest)
	w := p.win
	p.self.mode = GameCreative
	from, to := slotKey{protocol.ContainerHotBar, 0}, slotKey{protocol.ContainerInventory, 9}
	var st protocol.ItemStack
	for id := int32(1); id < 2000; id++ {
		st = protocol.ItemStack{ItemType: protocol.ItemType{NetworkID: id}, Count: 5}
		if p.javaID(st) > 0 {
			break
		}
	}
	inst := protocol.ItemInstance{StackNetworkID: 7, Stack: st}
	w.auth[from] = inst
	sets := []creativeSet{{9, jitem.Stack{ID: p.javaID(st), Count: 5}}, {36, jitem.Stack{}}}
	if !w.creativeMove(sets) {
		t.Fatal("not a move")
	}
	if w.auth[from].Stack.Count != 0 || w.auth[to].Stack.Count != 5 || w.auth[to].Stack.NetworkID != st.NetworkID || w.auth[cursorKey].Stack.Count != 0 {
		t.Fatal("slots after:", w.auth[from], w.auth[to], w.auth[cursorKey])
	}
	if w.creativeMove([]creativeSet{{10, jitem.Stack{ID: p.javaID(st), Count: 1}}}) {
		t.Fatal("an item from nothing is not a move")
	}
}
