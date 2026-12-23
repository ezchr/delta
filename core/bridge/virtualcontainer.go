package bridge

import (
	"github.com/ezchr/go-mcjava/latest"
	"github.com/ezchr/go-mcjava/wire"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// Virtual containers (1.26.70): chest windows of 1 to 54 slots with no block or entity, what menus of
// server plugins and the script API open. The open packet brings the title and the items; later changes
// come as usual by window id. Closing takes three steps: the server may ask for it (Request), the client
// says the screen is gone (Closed) and the server answers that (Confirmed).

// virtualEntity marks a window that belongs to no block (windows.go looks at the block at pos for 0 and -1).
const virtualEntity = -2

func init() {
	OnTick(func(p *Player) {
		if w := p.win; w.linger != nil && w.cur == nil {
			if w.lingerWait--; w.lingerWait <= 0 {
				w.endLinger()
			}
		}
	})
	OnBedrock(packet.IDVirtualContainerOpen, func(p *Player, pk *packet.VirtualContainerOpen) {
		w := p.win
		p.log.Debug("virtual container open", "window", pk.WindowID, "session", pk.SessionID, "slots", len(pk.Content))
		w.returnItems()
		w.lingerJava()
		w.invOpen, w.invWindow = false, 0
		w.cur = &window{bid: pk.WindowID, typ: protocol.ContainerTypeVirtualContainer, entity: virtualEntity,
			cid: protocol.ContainerVirtualContainer, size: len(pk.Content), session: pk.SessionID, named: pk.Title}
		for i, it := range pk.Content {
			w.auth[slotKey{protocol.ContainerVirtualContainer, byte(i)}] = it
		}
		w.showWindow()
	})
	OnBedrock(packet.IDVirtualContainerClose, func(p *Player, pk *packet.VirtualContainerClose) {
		c := p.win.cur
		if pk.Kind != packet.VirtualContainerCloseKindRequest || c == nil || c.typ != protocol.ContainerTypeVirtualContainer || c.session != pk.SessionID {
			return
		}
		p.win.returnItems()
		p.win.lingerJava()
		p.Write(&packet.VirtualContainerClose{SessionID: pk.SessionID, Kind: packet.VirtualContainerCloseKindClosed,
			Cause: packet.VirtualContainerCloseCauseServerRequested})
		p.win.updateResult()
	})
}

// lingerTicks is how long a Java screen outlives the server's window: a menu's next page closes the old
// window and opens another, which then takes the screen over without a flicker.
const lingerTicks = 3

// lingerJava is closeJava with the screen left for a next window.
func (w *Windows) lingerJava() {
	if c := w.cur; c != nil && c.shown {
		w.linger, w.lingerWait = c, lingerTicks
	}
	w.cur, w.open = nil, 0
}

// endLinger closes a screen no window took over.
func (w *Windows) endLinger() {
	if c := w.linger; c != nil {
		w.linger = nil
		wr := w.p.pk()
		wr.VarInt(c.jid)
		w.p.send(latest.ClientboundPlayContainerClose, wr)
	}
}

// closedWindow tells the server that its window is closed on the client.
func (p *Player) closedWindow(c *window) {
	if c.typ == protocol.ContainerTypeVirtualContainer {
		p.Write(&packet.VirtualContainerClose{SessionID: c.session, Kind: packet.VirtualContainerCloseKindClosed,
			Cause: packet.VirtualContainerCloseCauseUserClosed})
		return
	}
	p.Write(&packet.ContainerClose{WindowID: c.bid, ContainerType: c.typ})
}

// showDialog shows a dialog; a screen left from a closed window goes first (its close would take the dialog away).
func (p *Player) showDialog(w *wire.Writer) {
	if p.win != nil {
		p.win.endLinger()
	}
	p.send(latest.ClientboundPlayShowDialog, w)
}
