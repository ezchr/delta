package anim

import "math"

// Ahead plays a State a little into the future, so a display can be sent one long interpolation
// to where its part will be, instead of a pose every few ticks: an animation is a function of
// time while nothing about the entity changes. When something does (it starts to walk, its fuse
// is lit), the poses looked up before no longer hold: Step says so, and they are made again.
type Ahead struct {
	st, fut *State
	parts   []Part
	k       float64 // the entity's scale
	buf     [][]PartPose
	keys    []playing
	tick    int
	redone  int // the tick the future was last made again
}

// playing is the interpolation a part's display plays now.
type playing struct {
	from, to   PartPose
	start, dur int
	sent       int // the duration its display has
}

// LookAhead is how many ticks of the future are known, and the longest interpolation.
const LookAhead = 40

// NewAhead starts playing parts with st, whose inputs the caller keeps (In). The first pose of
// each part (Now) is what its display must be made with.
func NewAhead(st *State, parts []Part, k float64) *Ahead {
	a := &Ahead{st: st, parts: parts, k: k, keys: make([]playing, len(parts))}
	a.foresee()
	for i, p := range a.buf[0] {
		a.keys[i] = playing{from: p, to: p}
	}
	return a
}

func (a *Ahead) poses(s *State) []PartPose {
	out := make([]PartPose, len(a.parts))
	k := float32(a.k * s.Scale())
	for i, p := range a.parts {
		ps := s.Pose(p.Bone, p.K)
		for j := range ps.T {
			ps.T[j] *= k
			ps.S[j] *= k
		}
		out[i] = ps
	}
	return out
}

// foresee makes the future again from the entity's state now.
func (a *Ahead) foresee() {
	a.fut = a.st.Clone()
	a.buf = append(a.buf[:0], a.poses(a.fut))
	for len(a.buf) <= LookAhead {
		a.fut.Step(0.05)
		a.buf = append(a.buf, a.poses(a.fut))
	}
	a.redone = a.tick
}

// Now is the pose of part i now, as the animation has it.
func (a *Ahead) Now(i int) PartPose { return a.buf[0][i] }

// Step advances the animation by a tick; allow is how far, in blocks, a drawn part may be off.
// It calls send for every display that needs a new interpolation: to pose to, over dur ticks. from
// is the last pose it was sent: what is the same in both need not be sent again (nor dur, unless newDur).
func (a *Ahead) Step(allow float64, send func(i int, from, to PartPose, dur int, newDur bool)) {
	a.tick++
	a.st.Step(0.05)
	a.fut.In = a.st.In
	a.fut.Step(0.05)
	a.buf = append(a.buf[1:], a.poses(a.fut))
	now := a.poses(a.st)
	for i := range now {
		if Gap(now[i], a.buf[0][i]) > allow/4 && a.tick-a.redone >= 2 {
			a.foresee()
			break
		}
	}
	for i := range a.keys {
		k := &a.keys[i]
		at := float32(1)
		if e := a.tick - k.start; e < k.dur {
			at = float32(e) / float32(k.dur)
			// Still playing: on its way to where the part will be, or not any more?
			if Gap(Mix(k.from, k.to, at), a.buf[0][i]) <= allow*1.5 && Gap(k.to, a.buf[k.dur-e][i]) <= allow*1.5 {
				continue
			}
		}
		from := Mix(k.from, k.to, at)
		n := LookAhead
		for ; n > 1; n-- {
			if a.fits(from, i, n, allow) {
				break
			}
		}
		to := a.buf[n][i]
		if still := Gap(from, to) < allow/8; still && a.fits(from, i, n, allow/8) {
			continue // it stands still
		}
		was, sent := k.to, k.sent
		// Float noise in what stands still is not worth its bytes.
		if same(was.T[:], to.T[:]) {
			to.T = was.T
		}
		if same(was.Q[:], to.Q[:]) {
			to.Q = was.Q
		}
		if same(was.S[:], to.S[:]) {
			to.S = was.S
		}
		if to == was {
			*k = playing{from: to, to: to, start: a.tick, dur: n, sent: sent}
			continue
		}
		*k = playing{from: from, to: to, start: a.tick, dur: n, sent: n}
		send(i, was, to, n, n != sent)
	}
}

// fits reports whether the straight way from from to the pose n ticks ahead stays within allow
// of the animation.
func (a *Ahead) fits(from PartPose, i, n int, allow float64) bool {
	to := a.buf[n][i]
	for t := n / 2; t > 0; t-- { // the middle first: it is off the most
		if Gap(Mix(from, to, float32(t)/float32(n)), a.buf[t][i]) > allow ||
			Gap(Mix(from, to, float32(n-t)/float32(n)), a.buf[n-t][i]) > allow {
			return false
		}
	}
	return true
}

// Mix is the pose k of the way from a to b, as the client works it out.
func Mix(a, b PartPose, k float32) PartPose {
	if k >= 1 {
		return b
	}
	var o PartPose
	for i := range a.T {
		o.T[i] = a.T[i] + (b.T[i]-a.T[i])*k
		o.S[i] = a.S[i] + (b.S[i]-a.S[i])*k
	}
	dot := 0.0
	for i := range a.Q {
		dot += float64(a.Q[i]) * float64(b.Q[i])
	}
	sign := 1.0
	if dot < 0 {
		dot, sign = -dot, -1
	}
	u, v := 1-float64(k), float64(k)
	if dot < 0.9999 {
		th := math.Acos(dot)
		u, v = math.Sin(u*th)/math.Sin(th), math.Sin(v*th)/math.Sin(th)
	}
	for i := range a.Q {
		o.Q[i] = float32(u*float64(a.Q[i]) + sign*v*float64(b.Q[i]))
	}
	return o
}

// Gap is about how far apart, in blocks, two poses put a part that reaches half a block from
// its pivot.
func Gap(a, b PartPose) float64 {
	var d2, dot float64
	for i := range a.T {
		d := float64(a.T[i] - b.T[i])
		d2 += d * d
	}
	for i := range a.Q {
		dot += float64(a.Q[i]) * float64(b.Q[i])
	}
	angle := 2 * math.Acos(math.Min(1, math.Abs(dot)))
	if angle < 2e-3 {
		angle = 0 // float32 noise
	}
	return math.Sqrt(d2) + 0.5*angle + 0.5*math.Abs(float64(a.S[0]-b.S[0]))
}

// Clone is a copy of the state that goes on by itself.
func (s *State) Clone() *State {
	c := *s
	c.OnEffect = nil
	c.times = append([]float64(nil), s.times...)
	c.done = append([]bool(nil), s.done...)
	c.ctrl = append([]ctrlState(nil), s.ctrl...)
	c.acc = append([]boneAcc(nil), s.acc...)
	c.glob = append([]Xform(nil), s.glob...)
	c.over = append([]overlay(nil), s.over...)
	c.env = s.env.Clone(&c)
	return &c
}

// Rest says the display was left alone for a while: whatever it was sent has been played.
func (a *Ahead) Rest() {
	for i := range a.keys {
		a.keys[i].dur = 0
	}
	a.foresee()
}

func same(a, b []float32) bool {
	for i := range a {
		if d := a[i] - b[i]; d > 1e-4 || d < -1e-4 {
			return false
		}
	}
	return true
}
