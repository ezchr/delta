package javapack

import (
	"testing"

	"github.com/ezchr/delta/bedrockpack/anim"
)

// TestAhead plays what Ahead sends the way a client does, and compares it with the animation.
func TestAhead(t *testing.T) {
	res, _ := convertFiles(t, AnimatedPack(3), 4)
	for id, e := range res.Entities {
		if !e.Anim.Moves() {
			continue
		}
		const allow = 0.02
		st := e.Anim.Rig().NewState(1)
		st.In.OnGround = true
		a := anim.NewAhead(st, e.Anim.Parts, 1)
		type shown struct {
			from, to   anim.PartPose
			start, dur int
		}
		client := make([]shown, len(e.Anim.Parts))
		for i := range client {
			client[i] = shown{from: a.Now(i), to: a.Now(i)}
		}
		at := func(c shown, tick int) anim.PartPose {
			if tick-c.start >= c.dur {
				return c.to
			}
			return anim.Mix(c.from, c.to, float32(tick-c.start)/float32(c.dur))
		}
		sent, worst := 0, 0.0
		const ticks = 600
		for tick := 1; tick <= ticks; tick++ {
			switch tick { // it starts to walk, and stops
			case 200:
				st.In.GroundSpeed = 3
			case 400:
				st.In.GroundSpeed = 0
			}
			a.Step(allow, func(i int, _, to anim.PartPose, dur int, _ bool) {
				client[i] = shown{from: at(client[i], tick), to: to, start: tick, dur: dur}
				sent++
			})
			for i, c := range client {
				if tick%200 > 10 {
					worst = max(worst, anim.Gap(at(c, tick), a.Now(i)))
				}
			}
		}
		if worst > 2.5*allow {
			t.Errorf("%s: a part is %.3f blocks off", id, worst)
		}
		if all := ticks * len(client); sent > all/2 {
			t.Errorf("%s: %d poses sent in %d part ticks", id, sent, all)
		}
		t.Logf("%s: %d parts, %d poses in %d ticks, worst %.4f", id, len(client), sent, ticks, worst)
	}
}
