package particles

import (
	"encoding/json"
	"image"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/ezchr/delta/bedrockpack/molang"
)

// Effect is a particle effect as Java can show it: one Java particle type, how many of it come and
// when, where around the effect and how fast. Java decides a particle's lifetime itself.
type Effect struct {
	ID string
	Particle
	// Size is the size option of dust and dust_color_transition (1: redstone dust).
	Size float32
	// Tinted says the effect takes its colour from the variable.color it is spawned with.
	Tinted bool
	// Burst particles come when a run starts, Rate more every tick of the run's Active ticks. An
	// effect with Loop runs again, Sleep ticks after each run.
	Burst         int
	Rate          float64
	Active, Sleep int
	Loop          bool
	// Offset is the middle of where they appear, Spread how far around it (the standard deviation on
	// each axis), in blocks.
	Offset, Spread [3]float64
	// Velocity is which way they all go, or else Speed how fast each goes its own way, in blocks a
	// tick.
	Velocity [3]float64
	Speed    float64
	// Also are the effects its events start with it.
	Also []string
	// Note says what could not be matched ("" if nothing).
	Note string
}

// What an effect may cost at most, whatever its file says.
const (
	MaxBurst  = 16  // particles at once
	MaxRate   = 2.0 // particles a tick
	MaxActive = 200 // ticks one run takes, and an effect nothing stops keeps looping
	maxAlso   = 4
	maxReach  = 8.0 // blocks from the effect's place, on each axis
)

// dustHalf is half the width of a drawn dust particle of size 1, in blocks, on average
// (SingleQuadParticle's quadSize times DustParticleBase's 0.75). Bedrock's size is half the width too.
const dustHalf = 0.1125

// looks are words in an effect's texture or name that say what it shows. The first that fits counts.
var looks = []struct{ word, java string }{
	{"firework", "firework"}, {"soul_f", "soul_fire_flame"}, {"blue_flame", "soul_fire_flame"}, {"flame", "flame"}, {"fire", "flame"},
	{"smoke", "smoke"}, {"crit", "crit"}, {"bubble", "bubble_pop"}, {"heart", "heart"}, {"snow", "snowflake"}, {"splash", "splash"},
	{"cloud", "cloud"}, {"portal", "portal"}, {"explosion", "explosion"}, {"lava", "lava"}, {"electric", "electric_spark"},
}

type file struct {
	Effect struct {
		Description struct {
			ID     string `json:"identifier"`
			Render struct {
				Material string `json:"material"`
				Texture  string `json:"texture"`
			} `json:"basic_render_parameters"`
		} `json:"description"`
		Components map[string]json.RawMessage `json:"components"`
		Events     map[string]json.RawMessage `json:"events"`
	} `json:"particle_effect"`
}

// Parse reads a particle effect file (JSON without comments) and picks the Java particle closest to
// it: a vanilla effect's own by table, dust in its colours for a coloured one, the vanilla particle
// whose picture it shows or that its name speaks of, or else dust in the colour of its texture.
// texture gives a texture of the packs by its path (nil: there are none). ok is false for a file
// that is no particle effect.
func Parse(data []byte, texture func(path string) image.Image) (e *Effect, ok bool) {
	defer func() {
		if recover() != nil { // a file shaped in a way nothing here expects
			ok = e != nil && e.ID != ""
			if ok {
				*e = Effect{ID: e.ID, Particle: Particle{Java: "poof"}, Burst: 1, Note: "file not readable, shown as poof"}
			}
		}
	}()
	e = &Effect{}
	var f file
	if json.Unmarshal(data, &f) != nil || f.Effect.Description.ID == "" {
		return nil, false
	}
	e.ID = f.Effect.Description.ID
	r := &reader{c: f.Effect.Components, syms: molang.NewSymbols()}
	for i := range r.envs {
		r.envs[i] = molang.NewEnv(noHost{}, uint64(i+1))
	}
	life := r.life()
	r.timing(e, life)
	r.place(e, life)
	e.Also = also(r, f.Effect.Events)
	if e.Burst == 0 && e.Rate == 0 && len(e.Also) > 0 {
		return e, true // it only starts others
	}
	r.look(e, f.Effect.Description.Render.Texture, strings.Contains(f.Effect.Description.Render.Material, "add"), texture)
	if strings.HasPrefix(e.Java, "dust") {
		// Java's dust hardly moves: what Bedrock's reach by flying is where dust appears.
		reach := life * 20 * 0.25
		for i := range e.Spread {
			e.Offset[i] = clamp(e.Offset[i]+e.Velocity[i]*reach, -maxReach, maxReach)
			e.Spread[i] = min(e.Spread[i]+(math.Abs(e.Velocity[i])/2+e.Speed)*reach, maxReach/2)
		}
		e.Velocity, e.Speed = [3]float64{}, 0
	}
	return e, true
}

// samples is how many particles an expression is worked out for: their randoms differ.
const samples = 16

// reader works out an effect's components.
type reader struct {
	c    map[string]json.RawMessage
	syms *molang.Symbols
	envs [samples]*molang.Env
	// colour: an expression asked for variable.color.
	colour bool
}

// noHost answers the queries: there is no entity.
type noHost struct{}

func (noHost) Query(molang.Query, []float64) float64 { return 0 }

// get is the component minecraft:name, false if the effect has none.
func (r *reader) get(name string, v any) bool {
	raw, ok := r.c["minecraft:"+name]
	return ok && json.Unmarshal(raw, v) == nil
}

// at sets how far a particle is in its life, 0 to 1, and what the randoms of each sample are.
func (r *reader) at(age, life, emitter float64) {
	for i, e := range r.envs {
		set := func(n string, v float64) { e.Set(r.syms.Var(n), v) }
		set("particle_age", age*life)
		set("particle_lifetime", life)
		set("emitter_age", emitter)
		set("emitter_lifetime", max(emitter, 1))
		for _, c := range []string{"r", "g", "b", "a"} {
			set("color."+c, 1) // what Tinted colours
		}
		for j := 1; j <= 4; j++ {
			k := float64((i*(2*j+1) + j) % samples)
			set("particle_random_"+strconv.Itoa(j), (k+0.5)/samples)
			set("emitter_random_"+strconv.Itoa(j), 0.5)
		}
	}
}

// all works an expression out for every sample; false if it cannot be.
func (r *reader) all(raw json.RawMessage) (out [samples]float64, ok bool) {
	var f float64
	if json.Unmarshal(raw, &f) == nil {
		for i := range out {
			out[i] = f
		}
		return out, string(raw) != "null" && len(raw) > 0
	}
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return out, true
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return out, false
	}
	x, err := molang.Compile(s, r.syms)
	if err != nil {
		return out, false
	}
	if l := strings.ToLower(s); strings.Contains(l, "variable.color") || strings.Contains(l, "v.color") {
		r.colour = true
	}
	for i, e := range r.envs {
		if v := x.Eval(e); !math.IsNaN(v) && !math.IsInf(v, 0) {
			out[i] = v
		}
	}
	return out, true
}

// num is the mean of an expression, def if it cannot be worked out.
func (r *reader) num(raw json.RawMessage, def float64) float64 {
	v, ok := r.all(raw)
	if !ok {
		return def
	}
	return mean(v)
}

func mean(v [samples]float64) float64 {
	sum := 0.0
	for _, x := range v {
		sum += x
	}
	return sum / samples
}

func deviation(v [samples]float64) float64 {
	m, sum := mean(v), 0.0
	for _, x := range v {
		sum += (x - m) * (x - m)
	}
	return math.Sqrt(sum / samples)
}

func clamp(v, lo, hi float64) float64 { return max(lo, min(hi, v)) }

// life is how long a particle lives, in seconds.
func (r *reader) life() float64 {
	r.at(0, 1, 0)
	var l struct {
		Max    json.RawMessage `json:"max_lifetime"`
		Expire json.RawMessage `json:"expiration_expression"`
	}
	r.get("particle_lifetime_expression", &l)
	if v := r.num(l.Max, 0); v > 0 {
		return clamp(v, 0.05, 20)
	}
	if len(l.Expire) > 0 {
		for t := 0.25; t < 10; t += 0.25 {
			r.at(1, t, t)
			if r.num(l.Expire, 0) > 0.5 {
				return t
			}
		}
	}
	return 1
}

// timing is how many particles come, and when.
func (r *reader) timing(e *Effect, life float64) {
	r.at(0, life, 0)
	var n struct {
		Num  json.RawMessage `json:"num_particles"`
		Rate json.RawMessage `json:"spawn_rate"`
		Max  json.RawMessage `json:"max_particles"`
	}
	if r.get("emitter_rate_instant", &n) {
		e.Burst = int(clamp(math.Round(r.num(n.Num, 10)), 1, MaxBurst))
	}
	if r.get("emitter_rate_steady", &n) {
		rate := r.num(n.Rate, 1)
		if most := r.num(n.Max, 50); most > 0 {
			rate = min(rate, most/life)
		}
		e.Rate = clamp(rate/20, 0.05, MaxRate)
	}
	if _, ok := r.c["minecraft:emitter_rate_manual"]; ok && e.Burst == 0 && e.Rate == 0 {
		e.Burst = 1 // the game makes them one by one
	}
	ticks := func(sec float64) int { return int(clamp(math.Round(sec*20), 1, MaxActive)) }
	var t struct {
		Active json.RawMessage `json:"active_time"`
		Sleep  json.RawMessage `json:"sleep_time"`
		Expire json.RawMessage `json:"expiration_expression"`
	}
	e.Active = ticks(10)
	switch {
	case r.get("emitter_lifetime_once", &t):
		e.Active = ticks(r.num(t.Active, 10))
	case r.get("emitter_lifetime_looping", &t):
		e.Loop, e.Active = true, ticks(r.num(t.Active, 10))
		if s := r.num(t.Sleep, 0); s > 0 {
			e.Sleep = ticks(s)
		}
	case r.get("emitter_lifetime_expression", &t) && len(t.Expire) > 0:
		for a := 0.1; a < 10; a += 0.1 {
			r.at(0, life, a)
			if r.num(t.Expire, 0) > 0.5 {
				e.Active = ticks(a)
				break
			}
		}
		r.at(0, life, 0)
	}
	if e.Rate == 0 && !e.Loop {
		e.Active = 0
	}
}

// vec works out a list of three expressions.
func (r *reader) vec(raw json.RawMessage) (out [3][samples]float64, ok bool) {
	var l []json.RawMessage
	if json.Unmarshal(raw, &l) != nil || len(l) != 3 {
		return out, false
	}
	for i := range l {
		out[i], _ = r.all(l[i])
	}
	return out, true
}

// place is where the particles appear, and how they move.
func (r *reader) place(e *Effect, life float64) {
	r.at(0, life, 0)
	var s struct {
		Offset    json.RawMessage `json:"offset"`
		Radius    json.RawMessage `json:"radius"`
		Half      json.RawMessage `json:"half_dimensions"`
		Normal    json.RawMessage `json:"plane_normal"`
		Surface   bool            `json:"surface_only"`
		Direction json.RawMessage `json:"direction"`
	}
	for _, shape := range []string{"point", "sphere", "box", "disc", "custom", "entity_aabb"} {
		if !r.get("emitter_shape_"+shape, &s) {
			continue
		}
		var size [3]float64
		switch shape {
		case "sphere", "disc":
			rad := math.Abs(r.num(s.Radius, 1))
			k := 0.45 // the standard deviation of a full ball on an axis, and 0.58 of its surface
			if shape == "disc" {
				k = 0.5
			}
			if s.Surface {
				k *= 1.3
			}
			size = [3]float64{rad * k, rad * k, rad * k}
			if shape == "disc" {
				var axis string
				normal := 1
				if json.Unmarshal(s.Normal, &axis) == nil && len(axis) == 1 && axis != "" {
					normal = max(0, strings.Index("xyz", strings.ToLower(axis)))
				} else if n, ok := r.vec(s.Normal); ok {
					for i := range n {
						if math.Abs(mean(n[i])) > math.Abs(mean(n[normal])) {
							normal = i
						}
					}
				}
				size[normal] = 0
			}
		case "box":
			if h, ok := r.vec(s.Half); ok {
				for i := range h {
					size[i] = math.Abs(mean(h[i])) * 0.58
				}
			}
		case "entity_aabb":
			size, e.Offset[1] = [3]float64{0.3, 0.5, 0.3}, 0.9
		}
		if o, ok := r.vec(s.Offset); ok {
			for i := range o {
				e.Offset[i] += mean(o[i])
				size[i] += deviation(o[i])
			}
		}
		for i := range size {
			e.Offset[i], e.Spread[i] = clamp(e.Offset[i], -maxReach, maxReach), min(size[i], maxReach/2)
		}
		break
	}

	raw := r.c["minecraft:particle_initial_speed"]
	v, vector := r.vec(raw)
	d, directed := r.vec(s.Direction)
	if !vector {
		speed, ok := r.all(raw)
		if !ok {
			speed = [samples]float64{}
		}
		if !directed {
			e.Speed = math.Abs(mean(speed)) / 20 // away from the middle: every way
			speed = [samples]float64{}
		}
		for i := range speed {
			if l := math.Sqrt(d[0][i]*d[0][i] + d[1][i]*d[1][i] + d[2][i]*d[2][i]); l > 0 {
				for a := range v {
					v[a][i] = d[a][i] / l * speed[i]
				}
			}
		}
	}
	var m struct {
		Acc json.RawMessage `json:"linear_acceleration"`
	}
	if r.get("particle_motion_dynamic", &m) {
		if a, ok := r.vec(m.Acc); ok {
			for i := range a {
				for j := range a[i] {
					v[i][j] += a[i][j] * life / 2 // how fast it is halfway
				}
			}
		}
	}
	var way, scatter float64
	var mid [3]float64
	for i := range v {
		mid[i] = mean(v[i]) / 20
		way += mid[i] * mid[i]
		dev := deviation(v[i]) / 20
		scatter += dev * dev
	}
	way, scatter = math.Sqrt(way), math.Sqrt(scatter)
	if way > 1 { // a block a tick is as fast as it gets
		for i := range mid {
			mid[i] /= way
		}
	}
	if way > 1e-4 && way >= scatter && way >= e.Speed {
		e.Velocity, e.Speed = mid, 0
	} else {
		e.Speed = min(max(e.Speed, way, scatter), 1)
	}
}

// look picks the Java particle.
func (r *reader) look(e *Effect, texture string, additive bool, find func(string) image.Image) {
	if p, ok := named[e.ID]; ok { // the pack changes a vanilla effect
		e.Particle = p
	}
	var bill struct {
		Size json.RawMessage `json:"size"`
		UV   struct {
			W    float64         `json:"texture_width"`
			H    float64         `json:"texture_height"`
			UV   json.RawMessage `json:"uv"`
			Size json.RawMessage `json:"uv_size"`
			Flip *struct {
				Base json.RawMessage `json:"base_UV"`
				Size json.RawMessage `json:"size_UV"`
				Step json.RawMessage `json:"step_UV"`
				Max  json.RawMessage `json:"max_frame"`
			} `json:"flipbook"`
		} `json:"uv"`
	}
	r.get("particle_appearance_billboard", &bill)
	var tint struct {
		Color json.RawMessage `json:"color"`
	}
	hasTint := r.get("particle_appearance_tinting", &tint)

	// The size and colour at moments of a particle's life, each counting as much as it is seen.
	const steps = 10
	life := r.life()
	var size, seen float64
	var cols [steps][4]float64
	for i := range cols {
		age := (float64(i) + 0.5) / steps
		r.at(age, life, life*age)
		var l []json.RawMessage
		_ = json.Unmarshal(bill.Size, &l)
		s := 0.0
		for _, x := range l {
			s = max(s, math.Abs(r.num(x, 0)))
		}
		cols[i] = [4]float64{1, 1, 1, 1}
		if hasTint {
			if c, ok := r.tint(tint.Color); ok {
				cols[i] = c
			}
		}
		size += s * cols[i][3]
		seen += cols[i][3]
	}
	if seen > 0 {
		size /= seen
	}
	e.Size = 1
	if size > 0 {
		e.Size = float32(clamp(size/dustHalf, 0.2, 4))
	}
	e.Tinted = r.colour
	if e.Java != "" {
		return
	}

	// Where in the texture the picture is.
	pair := func(raw json.RawMessage) (p [2]float64, ok bool) {
		var l []json.RawMessage
		if json.Unmarshal(raw, &l) != nil || len(l) != 2 {
			return p, false
		}
		return [2]float64{r.num(l[0], 0), r.num(l[1], 0)}, true
	}
	var at, span [2]float64
	var hasUV bool
	w, h := max(bill.UV.W, 1), max(bill.UV.H, 1)
	if f := bill.UV.Flip; f != nil {
		at, hasUV = pair(f.Base)
		span, _ = pair(f.Size)
		step, _ := pair(f.Step)
		n := clamp(r.num(f.Max, 1)-1, 0, 256)
		for i := range span {
			span[i] += math.Abs(step[i]) * n
		}
	} else {
		at, hasUV = pair(bill.UV.UV)
		span, _ = pair(bill.UV.Size)
	}
	first, _ := mix(cols[:steps/2])
	last, faded := mix(cols[steps/2:])
	if !faded {
		last = first
	}
	whole, _ := mix(cols[:])

	var img image.Image
	if find != nil {
		img = find(texture)
	}
	base := [3]float64{1, 1, 1}
	if img != nil {
		var rect [4]float64
		if hasUV && span[0] > 0 && span[1] > 0 {
			rect = [4]float64{at[0] / w, at[1] / h, (at[0] + span[0]) / w, (at[1] + span[1]) / h}
		}
		base = average(img, rect, additive)
	}
	dust := func() {
		a, b := times(first, base), times(last, base)
		if distance(a, b) > 0.15 {
			e.Java, e.Colour, e.Colour2 = "dust_color_transition", argb(a), argb(b)
			return
		}
		e.Java, e.Colour = "dust", argb(times(whole, base))
	}
	if coloured(first) || coloured(last) || e.Tinted {
		dust()
		return
	}
	if img == nil && hasUV {
		if j, ok := cells[Cell(texture, at[0]/w, at[1]/h)]; ok {
			e.Java = j
			return
		}
	}
	file := strings.ToLower(texture[strings.LastIndexByte(texture, '/')+1:])
	_, name, _ := strings.Cut(strings.ToLower(e.ID), ":")
	for _, s := range []string{file, name} {
		for _, l := range looks {
			if strings.Contains(s, l.word) {
				e.Java = l.java
				return
			}
		}
	}
	if img != nil || hasTint {
		dust()
		return
	}
	e.Java, e.Note = "poof", "no colour and no known picture ("+texture+"), shown as poof"
}

// tint is a tinting component's colour now: r, g, b and a.
func (r *reader) tint(raw json.RawMessage) (c [4]float64, ok bool) {
	var g struct {
		Gradient json.RawMessage `json:"gradient"`
		At       json.RawMessage `json:"interpolant"`
	}
	if json.Unmarshal(raw, &g) != nil || len(g.Gradient) == 0 {
		return r.colourOf(raw)
	}
	type stop struct {
		at float64
		c  [4]float64
	}
	var stops []stop
	var list []json.RawMessage
	var byTime map[string]json.RawMessage
	if json.Unmarshal(g.Gradient, &list) == nil {
		for i, x := range list {
			if v, ok := r.colourOf(x); ok {
				stops = append(stops, stop{float64(i) / float64(max(len(list)-1, 1)), v})
			}
		}
	} else if json.Unmarshal(g.Gradient, &byTime) == nil {
		for k, x := range byTime {
			t, err := strconv.ParseFloat(strings.TrimSpace(k), 64)
			if v, ok := r.colourOf(x); ok && err == nil {
				stops = append(stops, stop{t, v})
			}
		}
	}
	if len(stops) == 0 {
		return c, false
	}
	sort.Slice(stops, func(i, j int) bool { return stops[i].at < stops[j].at })
	t := r.num(g.At, 0)
	for i, s := range stops {
		if t > s.at && i+1 < len(stops) {
			continue
		}
		if i == 0 || t >= s.at {
			return s.c, true
		}
		p := stops[i-1]
		k := (t - p.at) / (s.at - p.at)
		for j := range c {
			c[j] = p.c[j] + (s.c[j]-p.c[j])*k
		}
		return c, true
	}
	return c, false
}

// colourOf is a colour: "#RRGGBB", "#AARRGGBB", or a list of three or four expressions.
func (r *reader) colourOf(raw json.RawMessage) (c [4]float64, ok bool) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		s = strings.TrimPrefix(s, "#")
		v, err := strconv.ParseUint(s, 16, 32)
		if err != nil || len(s) != 6 && len(s) != 8 {
			return c, false
		}
		if len(s) == 6 {
			v |= 0xff << 24
		}
		return [4]float64{float64(v>>16&0xff) / 255, float64(v>>8&0xff) / 255, float64(v&0xff) / 255, float64(v>>24) / 255}, true
	}
	var l []json.RawMessage
	if json.Unmarshal(raw, &l) != nil || len(l) < 3 {
		return c, false
	}
	c[3] = 1
	for i := range min(len(l), 4) {
		c[i] = clamp(r.num(l[i], 1), 0, 1)
	}
	return c, true
}

// mix is the mean of colours, by how much each is seen; false if none is.
func mix(cols [][4]float64) (c [3]float64, ok bool) {
	var sum float64
	for _, x := range cols {
		for i := range c {
			c[i] += x[i] * x[3]
		}
		sum += x[3]
	}
	if sum < 1e-3 {
		return [3]float64{1, 1, 1}, false
	}
	for i := range c {
		c[i] /= sum
	}
	return c, true
}

func times(a, b [3]float64) [3]float64 { return [3]float64{a[0] * b[0], a[1] * b[1], a[2] * b[2]} }

func distance(a, b [3]float64) float64 {
	return max(math.Abs(a[0]-b[0]), math.Abs(a[1]-b[1]), math.Abs(a[2]-b[2]))
}

func argb(c [3]float64) uint32 {
	v := uint32(0xff)
	for _, x := range c {
		v = v<<8 | uint32(math.Round(clamp(x, 0, 1)*255))
	}
	return v
}

// coloured reports whether a colour is more than a shade of grey.
func coloured(c [3]float64) bool {
	hi, lo := max(c[0], c[1], c[2]), min(c[0], c[1], c[2])
	return hi > 0.1 && (hi-lo)/hi > 0.2
}

// average is the colour of the part rect (0 to 1; all 0: everything) of a picture. What an
// additive material draws dark is not seen.
func average(img image.Image, rect [4]float64, additive bool) [3]float64 {
	b := img.Bounds()
	if rect != ([4]float64{}) {
		part := image.Rect(b.Min.X+int(clamp(rect[0], 0, 1)*float64(b.Dx())), b.Min.Y+int(clamp(rect[1], 0, 1)*float64(b.Dy())),
			b.Min.X+int(math.Ceil(clamp(rect[2], 0, 1)*float64(b.Dx()))), b.Min.Y+int(math.Ceil(clamp(rect[3], 0, 1)*float64(b.Dy()))))
		if part = part.Intersect(b); !part.Empty() {
			b = part
		}
	}
	step := max(1, max(b.Dx(), b.Dy())/64)
	var sum [3]float64
	var weight float64
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			cr, cg, cb, ca := img.At(x, y).RGBA() // times alpha already
			k := 1.0
			if additive {
				k = float64(max(cr, cg, cb)) / 0xffff
			}
			sum[0] += float64(cr) * k
			sum[1] += float64(cg) * k
			sum[2] += float64(cb) * k
			weight += float64(ca) * k
		}
	}
	if weight == 0 {
		return [3]float64{1, 1, 1}
	}
	return [3]float64{sum[0] / weight, sum[1] / weight, sum[2] / weight}
}

// also are the effects an effect's creation event starts.
func also(r *reader, events map[string]json.RawMessage) []string {
	var l struct {
		Creation json.RawMessage `json:"creation_event"`
	}
	if !r.get("emitter_lifetime_events", &l) {
		return nil
	}
	var names []string
	var one string
	if json.Unmarshal(l.Creation, &one) == nil {
		names = []string{one}
	} else {
		_ = json.Unmarshal(l.Creation, &names)
	}
	var out []string
	var walk func(raw json.RawMessage, depth int)
	walk = func(raw json.RawMessage, depth int) {
		var ev struct {
			Particle struct {
				Effect string `json:"effect"`
			} `json:"particle_effect"`
			Sequence  []json.RawMessage `json:"sequence"`
			Randomize []json.RawMessage `json:"randomize"`
		}
		if depth > 3 || json.Unmarshal(raw, &ev) != nil {
			return
		}
		if ev.Particle.Effect != "" && len(out) < maxAlso {
			out = append(out, ev.Particle.Effect)
		}
		for _, x := range ev.Sequence {
			walk(x, depth+1)
		}
		if len(ev.Randomize) > 0 {
			walk(ev.Randomize[0], depth+1)
		}
	}
	for _, n := range names {
		walk(events[n], 0)
	}
	return out
}
