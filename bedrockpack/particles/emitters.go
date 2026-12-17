package particles

import "math/rand/v2"

// Draw is one level_particles packet: where (from the effect's place), the spread, the speed and
// the count. Count 0 is a single particle that goes Spread*Speed blocks a tick.
type Draw struct {
	At, Spread [3]float64
	Speed      float64
	Count      int
}

// maxWays is how many packets particles that all go one way are drawn with at most: a packet of
// several sends each its own way.
const maxWays = 4

// Draw draws n of the effect's particles.
func (e *Effect) Draw(n int, draw func(Draw)) {
	switch {
	case n <= 0 || e.Java == "":
	case e.Velocity != [3]float64{}:
		for range min(n, maxWays) {
			d := Draw{At: e.Offset, Spread: e.Velocity, Speed: 1}
			for i, s := range e.Spread {
				d.At[i] += rand.NormFloat64() * s
			}
			draw(d)
		}
	case n == 1 && e.Spread == [3]float64{} && e.Speed == 0:
		draw(Draw{At: e.Offset})
	default:
		draw(Draw{At: e.Offset, Spread: e.Spread, Speed: e.Speed, Count: n})
	}
}

// Set is the effects of a converted pack, by identifier.
type Set map[string]*Effect

// Find is the effect id: the packs' own, or a vanilla one from the table (a vanilla particle that
// takes its block or item from the world has none).
func (s Set) Find(id string) (*Effect, bool) {
	if e, ok := s[id]; ok {
		return e, true
	}
	p, ok := named[id]
	if !ok || NeedsData(p.Java) && p.Colour == 0 && p.Block == "" && p.Item == "" {
		return nil, false
	}
	e := &Effect{ID: id, Particle: p, Size: 1, Burst: 1}
	if Burst(id) {
		e.Burst, e.Spread, e.Speed = 8, [3]float64{0.3, 0.3, 0.3}, 0.05
	}
	return e, true
}

// maxRunning is how many effects that go on run for one player at once.
const maxRunning = 48

// Emitters plays effects for one player. It is not safe for use by several goroutines.
type Emitters struct {
	// Set is where effects are looked up.
	Set Set
	// Show draws a part of e, which is at pos; colour is what Start was given.
	Show func(e *Effect, pos [3]float64, d Draw, colour uint32)

	running []*emitter
}

type emitter struct {
	e      *Effect
	owner  any
	key    any
	held   bool
	where  func() ([3]float64, bool)
	colour uint32
	age    int // ticks in this run
	left   int // ticks until it ends, if nothing holds it
	due    float64
}

// Start starts the effect id where where says, which is asked again every tick (false: not shown
// for now). owner and key name it for Stop. An effect that loops ends by itself after MaxActive
// ticks, unless it is held: then it goes on until it is stopped. colour is the variable.color it is
// spawned with (ARGB, 0 for none). It reports whether there is such an effect.
func (m *Emitters) Start(id string, owner, key any, held bool, colour uint32, where func() ([3]float64, bool)) bool {
	return m.start(id, owner, key, held, colour, where, 0)
}

func (m *Emitters) start(id string, owner, key any, held bool, colour uint32, where func() ([3]float64, bool), depth int) bool {
	e, ok := m.Set.Find(id)
	if !ok {
		return false
	}
	if e.Loop && key != nil && depth == 0 {
		m.Stop(owner, key) // an animation that loops starts it again
	}
	em := &emitter{e: e, owner: owner, key: key, held: held, where: where, colour: colour, left: e.Active}
	if e.Loop {
		em.left = MaxActive
	}
	m.burst(em)
	if e.Active > 0 && (e.Rate > 0 || e.Loop) && len(m.running) < maxRunning {
		m.running = append(m.running, em)
	}
	if depth < 2 {
		for _, a := range e.Also {
			m.start(a, owner, key, held, colour, where, depth+1)
		}
	}
	return true
}

func (m *Emitters) burst(em *emitter) { m.show(em, em.e.Burst) }

func (m *Emitters) show(em *emitter, n int) {
	if n <= 0 {
		return
	}
	if pos, ok := em.where(); ok {
		em.e.Draw(n, func(d Draw) { m.Show(em.e, pos, d, em.colour) })
	}
}

// Stop ends the effects started with owner and key (key nil: all of owner's).
func (m *Emitters) Stop(owner, key any) {
	live := m.running[:0]
	for _, em := range m.running {
		if em.owner != owner || key != nil && em.key != key {
			live = append(live, em)
		}
	}
	clear(m.running[len(live):])
	m.running = live
}

// Clear ends everything.
func (m *Emitters) Clear() { m.running = nil }

// Tick goes on with the running effects. Call it every game tick.
func (m *Emitters) Tick() {
	live := m.running[:0]
	for _, em := range m.running {
		e := em.e
		if em.age < e.Active {
			em.due += e.Rate
			n := int(em.due)
			em.due -= float64(n)
			m.show(em, n)
		}
		em.age++
		em.left--
		if em.left <= 0 && !(em.held && e.Loop) {
			continue
		}
		if e.Loop && em.age >= e.Active+e.Sleep {
			em.age = 0
			m.burst(em)
		}
		live = append(live, em)
	}
	clear(m.running[len(live):])
	m.running = live
}
