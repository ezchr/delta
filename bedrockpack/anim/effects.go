package anim

import (
	"math"

	"github.com/ezchr/delta/bedrockpack/particles"
)

// Effect is a particle effect an animation or a controller's state starts. A rig has one for each
// place that names one, so the pointer tells them apart.
type Effect struct {
	// ID is the particle effect's identifier.
	ID string
	// Locator is where on the model it is (State.Point).
	Locator string
	// Held says it goes on until the controller leaves the state.
	Held bool
}

// Locator is a named place on a geometry: the bone it moves with, and where it is (Bedrock values).
type Locator struct {
	Bone string
	At   [3]float64
}

type locator struct {
	bone int
	at   [3]float64 // Java model space
}

type timedEffect struct {
	t float64
	*Effect
}

func (s *State) effects(list []*Effect, on bool) {
	if s.OnEffect == nil {
		return
	}
	for _, fx := range list {
		s.OnEffect(fx, on)
	}
}

// timed starts the effects of an animation whose clock goes from from to to, which may be past its
// end. The clock of an overlay that loops never starts over.
func (s *State) timed(an *animation, from, to float64) {
	if s.OnEffect == nil || len(an.fx) == 0 || !(to > from) {
		return
	}
	loops := an.loop == loopLoop && an.length > 0
	if loops {
		n := math.Floor(from / an.length)
		from, to = from-n*an.length, to-n*an.length
	}
	ends := !loops && an.length > 0 && to >= an.length
	for _, f := range an.fx {
		again := f.t < an.length && loops && f.t+an.length >= from && f.t+an.length < to
		if f.t >= from && f.t < to || ends && f.t >= from && f.t <= an.length || again {
			s.OnEffect(f.Effect, true)
		}
	}
}

// Point is where a locator is in the current pose, in blocks from the entity's feet for one that
// faces south (+z), as PartPose.T. The entity's feet for a locator the model does not have.
func (s *State) Point(name string) [3]float64 {
	l, ok := s.rig.locators[name]
	if !ok {
		return [3]float64{}
	}
	c := s.glob[l.bone].Apply(l.at)
	return [3]float64{-c[0] / 16, c[1] / 16, -c[2] / 16}
}

// Emit plays the animations' particle effects with m, under the name owner. place is where a point
// of the model (Point) is in the world now, false while the entity's effects are not to be seen.
func (s *State) Emit(m *particles.Emitters, owner any, place func(p [3]float64) ([3]float64, bool)) {
	s.OnEffect = func(fx *Effect, on bool) {
		if !on {
			m.Stop(owner, fx)
			return
		}
		m.Start(fx.ID, owner, fx, fx.Held, 0, func() ([3]float64, bool) { return place(s.Point(fx.Locator)) })
	}
}
