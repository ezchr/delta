package javapack

import (
	"encoding/json"
	"math"
	"strings"
)

// Bedrock geometry (models/**/*.geo.json, format 1.12+ and the legacy 1.8/1.10 layout) turned
// into Java model elements.
//
// Axes: Bedrock geometry is mirrored in x against the world (a Bedrock model faces -z with its
// right side at -x), so a point (x, y, z) of a Bedrock model is (-x, y, z) in Java model space,
// and a Bedrock rotation (rx, ry, rz) is (-rx, -ry, rz) there, applied in Z, Y, X order (the
// order Java's euler element rotation uses: Matrix4f.rotationZYX). Box UV strips are, left to
// right: the right side (east once the model faces north), front (north), left (west), back
// (south); top and bottom above the front and left strips, both turned 180 degrees in Java's
// face UV terms.

type geometry struct {
	id         string
	texW, texH float64
	bones      []geoBone
	parent     string // the legacy layout's parent, until resolveParents
}

type geoBone struct {
	Name        string     `json:"name"`
	Parent      string     `json:"parent"`
	Pivot       [3]float64 `json:"pivot"`
	Rotation    [3]float64 `json:"rotation"`
	Mirror      bool       `json:"mirror"`
	Inflate     float64    `json:"inflate"`
	NeverRender bool       `json:"neverRender"`
	Cubes       []geoCube  `json:"cubes"`
	// Locators are lists of three numbers, or objects with an "offset".
	Locators json.RawMessage `json:"locators"`
}

type geoCube struct {
	Origin   [3]float64      `json:"origin"`
	Size     [3]float64      `json:"size"`
	Inflate  *float64        `json:"inflate"`
	Pivot    *[3]float64     `json:"pivot"`
	Rotation [3]float64      `json:"rotation"`
	Mirror   *bool           `json:"mirror"`
	UV       json.RawMessage `json:"uv"`
}

// parseGeometries adds the geometries in one .geo.json file to out (by identifier).
func parseGeometries(b []byte, out map[string]*geometry) {
	var top map[string]json.RawMessage
	if json.Unmarshal(stripJSON(b), &top) != nil {
		return
	}
	if raw, ok := top["minecraft:geometry"]; ok {
		var raws []json.RawMessage
		if json.Unmarshal(raw, &raws) != nil {
			return
		}
		type entry struct {
			Description struct {
				Identifier string  `json:"identifier"`
				TexW       float64 `json:"texture_width"`
				TexH       float64 `json:"texture_height"`
			} `json:"description"`
			Bones []geoBone `json:"bones"`
		}
		for _, raw := range raws {
			var g entry // each on its own: one that is not readable costs only itself
			if json.Unmarshal(raw, &g) != nil || g.Description.Identifier == "" {
				continue
			}
			out[g.Description.Identifier] = &geometry{id: g.Description.Identifier, texW: g.Description.TexW, texH: g.Description.TexH, bones: g.Bones}
		}
		return
	}
	// Legacy: "geometry.name" or "geometry.name:geometry.parent" keys.
	type legacy struct {
		TexW  float64   `json:"texturewidth"`
		TexH  float64   `json:"textureheight"`
		Bones []geoBone `json:"bones"`
	}
	for k, raw := range top {
		if !strings.HasPrefix(k, "geometry.") {
			continue
		}
		var g legacy
		if json.Unmarshal(raw, &g) != nil {
			continue
		}
		id, parent, _ := strings.Cut(k, ":")
		out[id] = &geometry{id: id, texW: g.TexW, texH: g.TexH, bones: g.Bones, parent: parent}
	}
}

// resolveParents gives every legacy geometry what it inherits, once the packs' files are all read:
// a parent may be in another file, and have a parent itself.
func resolveParents(geos map[string]*geometry) {
	var resolve func(g *geometry)
	resolve = func(g *geometry) {
		p := geos[g.parent]
		g.parent = "" // done, and a cycle ends here
		if p == nil || p == g {
			return
		}
		resolve(p)
		if g.texW == 0 {
			g.texW, g.texH = p.texW, p.texH
		}
		// A child replaces its parent's bones by name and adds its own.
		have := map[string]bool{}
		for _, b := range g.bones {
			have[b.Name] = true
		}
		var bones []geoBone
		for _, b := range p.bones {
			if !have[b.Name] {
				bones = append(bones, b)
			}
		}
		g.bones = append(bones, g.bones...)
	}
	for _, g := range geos {
		resolve(g)
	}
}

// mat3 is a 3x3 rotation matrix (row major).
type mat3 [3][3]float64

var ident = mat3{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}

func (a mat3) mul(b mat3) mat3 {
	var m mat3
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			m[i][j] = a[i][0]*b[0][j] + a[i][1]*b[1][j] + a[i][2]*b[2][j]
		}
	}
	return m
}

func (a mat3) apply(v [3]float64) [3]float64 {
	return [3]float64{
		a[0][0]*v[0] + a[0][1]*v[1] + a[0][2]*v[2],
		a[1][0]*v[0] + a[1][1]*v[1] + a[1][2]*v[2],
		a[2][0]*v[0] + a[2][1]*v[1] + a[2][2]*v[2],
	}
}

func rotX(d float64) mat3 {
	s, c := math.Sincos(d * math.Pi / 180)
	return mat3{{1, 0, 0}, {0, c, -s}, {0, s, c}}
}
func rotY(d float64) mat3 {
	s, c := math.Sincos(d * math.Pi / 180)
	return mat3{{c, 0, s}, {0, 1, 0}, {-s, 0, c}}
}
func rotZ(d float64) mat3 {
	s, c := math.Sincos(d * math.Pi / 180)
	return mat3{{c, -s, 0}, {s, c, 0}, {0, 0, 1}}
}

// javaRot is a Bedrock rotation (degrees) as a rotation matrix in Java model space.
func javaRot(r [3]float64) mat3 {
	if r == ([3]float64{}) {
		return ident
	}
	return rotZ(r[2]).mul(rotY(-r[1])).mul(rotX(-r[0]))
}

// eulerZYX splits m = Rz(z) Ry(y) Rx(x) into its angles in degrees.
func eulerZYX(m mat3) (x, y, z float64) {
	sy := -m[2][0]
	sy = max(-1, min(1, sy))
	y = math.Asin(sy)
	if math.Abs(sy) < 0.99999 {
		x = math.Atan2(m[2][1], m[2][2])
		z = math.Atan2(m[1][0], m[0][0])
	} else {
		x = 0
		z = math.Atan2(-m[0][1], m[1][1])
	}
	const d = 180 / math.Pi
	return x * d, y * d, z * d
}

func isIdent(m mat3) bool {
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			want := 0.0
			if i == j {
				want = 1
			}
			if math.Abs(m[i][j]-want) > 1e-6 {
				return false
			}
		}
	}
	return true
}

// affine is v -> s*r*v + t (s 0 means 1: a plain rotation and translation).
type affine struct {
	r mat3
	t [3]float64
	s float64
}

func (a affine) sc() float64 {
	if a.s == 0 {
		return 1
	}
	return a.s
}

func (a affine) then(b affine) affine { // a after b
	bt := a.r.apply(b.t)
	k := a.sc()
	return affine{r: a.r.mul(b.r), s: k * b.sc(), t: [3]float64{k*bt[0] + a.t[0], k*bt[1] + a.t[1], k*bt[2] + a.t[2]}}
}

func (a affine) apply(v [3]float64) [3]float64 {
	w := a.r.apply(v)
	k := a.sc()
	return [3]float64{k*w[0] + a.t[0], k*w[1] + a.t[1], k*w[2] + a.t[2]}
}

// rotAbout is a rotation r about point p.
func rotAbout(p [3]float64, r mat3) affine {
	rp := r.apply(p)
	return affine{r: r, t: [3]float64{p[0] - rp[0], p[1] - rp[1], p[2] - rp[2]}}
}

// scaleAbout is a uniform scale k about point p.
func scaleAbout(p [3]float64, k float64) affine {
	return affine{r: ident, s: k, t: [3]float64{p[0] - k*p[0], p[1] - k*p[1], p[2] - k*p[2]}}
}

// boneAnim is an animation's pose of one bone, Bedrock values: rotation added to the bone's,
// position offset, uniform scale (0 means 1).
type boneAnim struct {
	rot, pos [3]float64
	scale    float64
}

// element is a Java model element in Java model space pixels (not yet fitted to -16..32).
type element struct {
	from, to [3]float64
	rotated  bool
	origin   [3]float64
	rx, ry   float64
	rz       float64
	faces    [6]face // north, east, south, west, up, down
}

type face struct {
	ok bool
	uv [4]float64 // texture pixels (scaled to 0..16 when written)
	// turn is how far the texture is turned on the face: 0, 90, 180 or 270 degrees.
	turn int
}

var faceNames = [6]string{"north", "east", "south", "west", "up", "down"}

// elements converts a geometry's cubes. Bones that are never rendered are left out.
func (g *geometry) elements() []element { return g.elementsWith(affine{r: ident}, nil) }

// elementsWith converts a geometry's cubes posed by anim (bone name, lower case -> pose) and then
// moved by pre (Java model space pixels to the space wanted).
func (g *geometry) elementsWith(pre affine, anim map[string]boneAnim) []element {
	byName := map[string]*geoBone{}
	for i := range g.bones {
		byName[strings.ToLower(g.bones[i].Name)] = &g.bones[i]
	}
	cache := map[string]affine{}
	var boneT func(b *geoBone, depth int) affine
	boneT = func(b *geoBone, depth int) affine {
		key := strings.ToLower(b.Name)
		if t, ok := cache[key]; ok {
			return t
		}
		t := affine{r: ident}
		if p := byName[strings.ToLower(b.Parent)]; p != nil && p != b && depth < 64 {
			t = boneT(p, depth+1)
		}
		piv := [3]float64{-b.Pivot[0], b.Pivot[1], b.Pivot[2]}
		a, posed := anim[key]
		if !posed {
			t = t.then(rotAbout(piv, javaRot(b.Rotation)))
			cache[key] = t
			return t
		}
		rot := [3]float64{b.Rotation[0] + a.rot[0], b.Rotation[1] + a.rot[1], b.Rotation[2] + a.rot[2]}
		local := rotAbout(piv, javaRot(rot))
		if a.scale != 0 && a.scale != 1 {
			local = local.then(scaleAbout(piv, a.scale))
		}
		if a.pos != ([3]float64{}) {
			local = affine{r: ident, t: [3]float64{-a.pos[0], a.pos[1], a.pos[2]}}.then(local)
		}
		t = t.then(local)
		cache[key] = t
		return t
	}
	var out []element
	for i := range g.bones {
		b := &g.bones[i]
		if b.NeverRender {
			continue
		}
		out = append(out, boneElements(b, pre.then(boneT(b, 0)))...)
	}
	return out
}

// cubeBox is a cube's box in Java model space before any rotation, inflated.
func cubeBox(b *geoBone, c *geoCube) (lo, hi [3]float64) {
	inf := b.Inflate
	if c.Inflate != nil {
		inf = *c.Inflate
	}
	lo = [3]float64{-(c.Origin[0] + c.Size[0]) - inf, c.Origin[1] - inf, c.Origin[2] - inf}
	hi = [3]float64{-c.Origin[0] + inf, c.Origin[1] + c.Size[1] + inf, c.Origin[2] + c.Size[2] + inf}
	return lo, hi
}

// boneElements converts one bone's cubes, the bone's model transform being bt.
func boneElements(b *geoBone, bt affine) []element {
	var out []element
	for i := range b.Cubes {
		c := &b.Cubes[i]
		mirror := b.Mirror
		if c.Mirror != nil {
			mirror = *c.Mirror
		}
		lo, hi := cubeBox(b, c)
		t := bt
		if c.Rotation != ([3]float64{}) {
			piv := [3]float64{-c.Origin[0] - c.Size[0]/2, c.Origin[1] + c.Size[1]/2, c.Origin[2] + c.Size[2]/2}
			if c.Pivot != nil {
				piv = [3]float64{-c.Pivot[0], c.Pivot[1], c.Pivot[2]}
			}
			t = t.then(rotAbout(piv, javaRot(c.Rotation)))
		}
		e := element{faces: cubeFaces(*c, mirror)}
		if isIdent(t.r) {
			e.from, e.to = t.apply(lo), t.apply(hi)
		} else {
			ctr := [3]float64{(lo[0] + hi[0]) / 2, (lo[1] + hi[1]) / 2, (lo[2] + hi[2]) / 2}
			o := t.apply(ctr)
			k := t.sc()
			for a := 0; a < 3; a++ {
				e.from[a] = (lo[a]-ctr[a])*k + o[a]
				e.to[a] = (hi[a]-ctr[a])*k + o[a]
			}
			e.rotated, e.origin = true, o
			e.rx, e.ry, e.rz = eulerZYX(t.r)
		}
		out = append(out, e)
	}
	return out
}

// cubeFaces is the UV of a cube's faces in texture pixels, in Java face terms.
func cubeFaces(c geoCube, mirror bool) [6]face {
	var f [6]face
	sx, sy, sz := c.Size[0], c.Size[1], c.Size[2]
	var box [2]float64
	if len(c.UV) > 0 && c.UV[0] == '[' {
		if json.Unmarshal(c.UV, &box) != nil {
			return f
		}
	} else if len(c.UV) > 0 && c.UV[0] == '{' {
		var per map[string]struct {
			UV     [2]float64  `json:"uv"`
			UVSize *[2]float64 `json:"uv_size"`
			Turn   float64     `json:"uv_rotation"`
		}
		if json.Unmarshal(c.UV, &per) != nil {
			return f
		}
		for i, n := range faceNames {
			p, ok := per[n]
			if !ok {
				continue
			}
			// Without a size the face takes as many texels as it is big.
			w, h := sx, sy
			switch {
			case i == 1 || i == 3:
				w = sz
			case i >= 4:
				h = sz
			}
			if p.UVSize != nil {
				w, h = p.UVSize[0], p.UVSize[1]
			}
			u, v := p.UV[0], p.UV[1]
			if i >= 4 { // up/down: turned 180 degrees
				f[i] = face{ok: true, uv: [4]float64{u + w, v + h, u, v}}
			} else {
				f[i] = face{ok: true, uv: [4]float64{u, v, u + w, v + h}}
			}
			if t := int(p.Turn); t%90 == 0 {
				f[i].turn = (t%360 + 360) % 360
			}
		}
		return f
	}
	u, v := box[0], box[1]
	// Box UV counts whole texels: the strips of a 8.5 wide cube are 8 wide.
	full := [3]float64{sx, sy, sz}
	sx, sy, sz = math.Floor(sx+1e-6), math.Floor(sy+1e-6), math.Floor(sz+1e-6)
	u1, u2, u3, u4 := u+sz, u+sz+sx, u+sz+sx+sz, u+2*sz+2*sx
	v1, v2 := v+sz, v+sz+sy
	f[0] = face{ok: true, uv: [4]float64{u1, v1, u2, v2}}     // north (front)
	f[1] = face{ok: true, uv: [4]float64{u, v1, u1, v2}}      // east (right side)
	f[2] = face{ok: true, uv: [4]float64{u3, v1, u4, v2}}     // south (back)
	f[3] = face{ok: true, uv: [4]float64{u2, v1, u3, v2}}     // west (left side)
	f[4] = face{ok: true, uv: [4]float64{u2, v1, u1, v}}      // up
	f[5] = face{ok: true, uv: [4]float64{u2 + sx, v1, u2, v}} // down
	if mirror {
		for i := 0; i < 4; i++ {
			f[i].uv[0], f[i].uv[2] = f[i].uv[2], f[i].uv[0]
		}
		f[1], f[3] = f[3], f[1]
		for i := 4; i < 6; i++ {
			f[i].uv[0], f[i].uv[2] = f[i].uv[2], f[i].uv[0]
		}
	}
	// Faces with no area (a plane's edges) are dropped.
	sx, sy, sz = full[0], full[1], full[2]
	if sx == 0 || sy == 0 {
		f[0].ok, f[2].ok = sx != 0 && sy != 0, sx != 0 && sy != 0
	}
	if sz == 0 || sy == 0 {
		f[1].ok, f[3].ok = sz != 0 && sy != 0, sz != 0 && sy != 0
	}
	if sx == 0 || sz == 0 {
		f[4].ok, f[5].ok = sx != 0 && sz != 0, sx != 0 && sz != 0
	}
	return f
}

// fit maps elements into Java's -16..32 model box. Entities (centre true) are centred on 8 and
// scaled down when bigger than the box; it returns the scale applied (<= 1) and the centre of the
// elements before it, in Java model space pixels. Blocks are moved from Bedrock's block origin
// (x/z centred on 0) to 0..16 and clamped.
func fit(els []element, entity bool) (k float64, centre [3]float64) {
	if len(els) == 0 {
		return 1, centre
	}
	lo := [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}
	hi := [3]float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for _, e := range els {
		for a := 0; a < 3; a++ {
			lo[a] = min(lo[a], e.from[a], e.to[a])
			hi[a] = max(hi[a], e.from[a], e.to[a])
		}
	}
	k = 1
	var shift [3]float64
	if entity {
		ext := max(hi[0]-lo[0], hi[1]-lo[1], hi[2]-lo[2])
		if ext > 46 {
			k = 46 / ext
		}
		for a := 0; a < 3; a++ {
			centre[a] = (lo[a] + hi[a]) / 2
		}
	} else {
		shift = [3]float64{8, 0, 8}
	}
	m := func(v [3]float64) [3]float64 {
		var o [3]float64
		for a := 0; a < 3; a++ {
			if entity {
				o[a] = 8 + (v[a]-centre[a])*k
			} else {
				o[a] = max(-16, min(32, v[a]+shift[a]))
			}
		}
		return o
	}
	for i := range els {
		e := &els[i]
		e.from, e.to = m(e.from), m(e.to)
		for a := 0; a < 3; a++ {
			if e.from[a] > e.to[a] {
				e.from[a], e.to[a] = e.to[a], e.from[a]
			}
		}
		if e.rotated {
			e.origin = m(e.origin)
		}
	}
	return k, centre
}

// modelJSON writes elements as a Java model using texture tex (texW x texH pixels).
func modelJSON(els []element, tex string, texW, texH float64) map[string]any {
	if texW <= 0 {
		texW = 16
	}
	if texH <= 0 {
		texH = 16
	}
	var list []any
	for _, e := range els {
		faces := map[string]any{}
		for i, f := range e.faces {
			if !f.ok {
				continue
			}
			fm := map[string]any{"uv": faceUV(f.uv, texW, texH), "texture": "#0"}
			if f.turn != 0 {
				fm["rotation"] = f.turn
			}
			faces[faceNames[i]] = fm
		}
		if len(faces) == 0 {
			continue
		}
		el := map[string]any{
			"from":  []float64{r3(e.from[0]), r3(e.from[1]), r3(e.from[2])},
			"to":    []float64{r3(e.to[0]), r3(e.to[1]), r3(e.to[2])},
			"faces": faces,
		}
		if e.rotated {
			rot := map[string]any{"origin": []float64{r3(e.origin[0]), r3(e.origin[1]), r3(e.origin[2])}}
			x, y, z := r3(e.rx), r3(e.ry), r3(e.rz)
			switch {
			case y == 0 && z == 0:
				rot["axis"], rot["angle"] = "x", x
			case x == 0 && z == 0:
				rot["axis"], rot["angle"] = "y", y
			case x == 0 && y == 0:
				rot["axis"], rot["angle"] = "z", z
			default: // several axes: the euler form (26.3)
				rot["x"], rot["y"], rot["z"] = x, y, z
			}
			el["rotation"] = rot
		}
		list = append(list, el)
	}
	return map[string]any{
		"textures": map[string]any{"0": tex, "particle": "#0"},
		"elements": list,
	}
}

// r3 rounds a model's coordinates and angles: a thousandth of a pixel is far below what is seen.
func r3(v float64) float64 { return math.Round(v*1000) / 1000 }

func r4(v float64) float64 { return math.Round(v*10000) / 10000 }

// faceUV is a face's texture rectangle (texture pixels) as Java's 0..16 UV, kept inside the
// texture. Bedrock draws a cube whose UV runs past the edge of its texture; a Java 26 client
// refuses such a model ("Cannot compute translucency out of bounds") and with it the whole pack.
func faceUV(uv [4]float64, texW, texH float64) []float64 {
	u0, u1 := fitUV(uv[0], uv[2], texW)
	v0, v1 := fitUV(uv[1], uv[3], texH)
	return []float64{r4(u0 * 16 / texW), r4(v0 * 16 / texH), r4(u1 * 16 / texW), r4(v1 * 16 / texH)}
}

// fitUV brings the span a..b (either order) into 0..size: a span wholly outside wraps around,
// as texture sampling does, and what still sticks out is cut off.
func fitUV(a, b, size float64) (float64, float64) {
	if size <= 0 {
		return 0, 0
	}
	lo, hi := math.Min(a, b), math.Max(a, b)
	if lo >= size || hi <= 0 {
		shift := math.Floor(lo/size) * size
		a, b = a-shift, b-shift
	}
	clamp := func(x float64) float64 { return math.Max(0, math.Min(size, x)) }
	return clamp(a), clamp(b)
}
