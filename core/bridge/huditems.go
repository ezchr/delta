package bridge

import (
	"math"
	"strconv"
	"time"

	"github.com/ezchr/delta/bedrockpack/javapack"
)

// The clock and the compasses a pack's HUD draws (javapack/huditem.go): which of their pictures
// is shown, by the rules the item in the hand follows on Java.

// hudPoint is a place a compass points to.
type hudPoint struct {
	x, z float64
	dim  string // Java dimension
	ok   bool
}

const overworldDim = "minecraft:overworld"

// hudItemFrames writes the positions into the overlay's globals; true when one changed.
func (p *Player) hudItemFrames() bool {
	st := &p.hudOv
	if st.globals == nil {
		st.globals = javapack.HudGlobals{}
	}
	now := time.Now()
	// With nothing to point at, the hand goes round, a turn in two seconds.
	spin := int(now.UnixMilli() / 63 % 32)
	t := p.clock.time
	if p.clock.cycle && !p.clock.at.IsZero() {
		t += now.Sub(p.clock.at).Milliseconds() / 50
	}
	clock := clockFrame(t)
	if p.javaDim != overworldDim {
		clock = spin * 2
	}
	changed := false
	set := func(item string, n int) {
		k, v := javapack.HudFrameKey(item), strconv.Itoa(n)
		if st.globals[k] != v {
			st.globals[k], changed = v, true
		}
	}
	point := func(to hudPoint) int {
		if !to.ok || to.dim != p.javaDim {
			return spin
		}
		return compassFrame(to.x-p.mv.pos[0], to.z-p.mv.pos[2], float64(p.mv.yaw))
	}
	set("clock", clock)
	set("compass", point(st.spawn))
	set("recovery_compass", point(st.death))
	return changed
}

// hudItemsMoved reports whether the overlay shows a moving item whose picture changed.
func (p *Player) hudItemsMoved() bool {
	ov := p.hudOverlay()
	return ov != nil && ov.Moving() && p.hudItemFrames()
}

// clockFrame is the clock's picture at a time of day: 0 is noon.
func clockFrame(t int64) int {
	d := unitMod(float64(t%24000)/24000 - 0.25)
	e := 0.5 - math.Cos(d*math.Pi)/2
	return int(math.Floor((d+(e-d)/3)*64+0.5)) % 64
}

// compassFrame is a compass's picture for a target dx, dz away seen with a yaw in degrees: 16
// is straight ahead.
func compassFrame(dx, dz, yaw float64) int {
	v := unitMod(0.5 - (yaw/360 - 0.25 - math.Atan2(dz, dx)/(2*math.Pi)))
	return (16 + int(math.Floor(v*32+0.5))) % 32
}

func unitMod(f float64) float64 { return f - math.Floor(f) }
