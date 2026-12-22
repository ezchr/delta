package bridge

import (
	"testing"
	"time"

	"github.com/ezchr/go-mcjava/latest"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// The client punches every tick while it mines and in the pause between two blocks: none of those is a
// swing at the air (each one was heard as a hit); a click at the air still is.
func TestMiningPunchIsNoMissedSwing(t *testing.T) {
	p, _ := movePlayer(t)
	punch := func(at time.Time) bool {
		javaIn(t, p, latest.ServerboundPlayPunch, nil)
		missed := p.missedSwing(at)
		p.mv.swungAtAir, p.mv.swingDidSomething = false, false
		return missed
	}
	now := time.Now()
	if !punch(now) {
		t.Fatal("a click at the air must be a missed swing")
	}
	a := &p.win.act
	a.breaking, a.breakPos = true, protocol.BlockPos{1, 63, 1}
	for i := range 20 {
		now = now.Add(50 * time.Millisecond)
		if punch(now) {
			t.Fatalf("tick %d of mining was a missed swing", i)
		}
	}
	a.breaking = false
	for i := range 5 {
		now = now.Add(50 * time.Millisecond)
		if punch(now) {
			t.Fatalf("tick %d after the block was a missed swing", i)
		}
	}
	if !punch(now.Add(200 * time.Millisecond)) {
		t.Fatal("a click at the air after mining must be a missed swing")
	}
}
