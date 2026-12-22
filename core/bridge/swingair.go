package bridge

import (
	"time"

	"github.com/ezchr/go-mcjava/latest"
)

// A Java 26.3 client sends punch for every arm swing: at the air, but also when it starts breaking
// a block, uses an item or hits an entity. Only a swing with none of those in the same tick is a
// swing at the air (the missed-swing input flag, which makes BDS play its "hit the air" sound).
//
// The client also keeps punching every tick while it holds the attack key on a block it mines, and in
// the 5 ticks it waits between two blocks (destroyDelay): those swings belong to the mining too.
func init() {
	notAir := func(p *Player, r *wireReader) error {
		p.mv.swingDidSomething = true
		return nil
	}
	OnJava(latest.ServerboundPlayPlayerAction, notAir)
	OnJava(latest.ServerboundPlayUseItemOn, notAir)
	OnJava(latest.ServerboundPlayUseItem, notAir)
	OnJava(latest.ServerboundPlayInteract, notAir)
}

// miningSwing is how long after a block the swings still belong to the mining: the client's 5 ticks and
// a little for the network.
const miningSwing = 350 * time.Millisecond

// missedSwing reports whether the client swung at the air since the last input.
func (p *Player) missedSwing(now time.Time) bool {
	m := &p.mv
	if a := &p.win.act; a.breaking || a.next != nil {
		m.lastDig = now
	}
	return m.swungAtAir && !m.swingDidSomething && now.Sub(m.lastDig) >= miningSwing
}
