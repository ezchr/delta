package javapack

import (
	"bytes"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/ezchr/delta/bedrockpack/anim"
)

// entities makes the item models of every custom client entity (resource pack entity/*.json):
// the geometry and texture of its "default" keys (or the first).
//
// An entity always gets one model of the whole mob, fitted into Java's model box; the bridge
// shows it on an item_display with Entity's transformation. An entity with animations
// (scripts.animate) also gets a model per moving part (anim.MakePlan decides which bones move
// together), each with the part's pivot at the model's centre, and Entity.Anim to pose them.
// Both are built in the pose the mob stands idle in rather than the geometry's bind pose (a
// T-pose in most packs), so the whole model and the bones that share a part look right.

// maxEntityAnimBones: a geometry with more bones than this is not animated.
const maxEntityAnimBones = 600

type entityDef struct {
	id                 string
	textures, geometry map[string]string
	animations         map[string]string
	effects            map[string]string // particle_effects
	renderControllers  []json.RawMessage
	scripts            struct {
		Animate      []json.RawMessage `json:"animate"`
		PreAnimation []string          `json:"pre_animation"`
		Initialize   []string          `json:"initialize"`
		Scale        json.RawMessage   `json:"scale"`
	}
}

// entityOut is one entity's models, made off the builder (workers run in parallel).
type entityOut struct {
	def   *entityDef
	geo   *geometry
	tex   texInfo
	whole map[string]any
	ent   Entity
	parts []map[string]any
	plan  []anim.Part // Model filled in when the files are written
	full  int         // the last full parts of plan and parts are the full-detail set
	src   *anim.Source
	notes []string
	err   string
	one   bool // the plan's only part draws the same as whole, which was made that part's model
	// varBy and vars are the other skins the render controller picks (Entity.Variants): value ->
	// texture; skins of another size than the default's are left out.
	varBy string
	vars  map[int]texInfo
}

func (b *builder) entities() {
	defs := map[string]*entityDef{}
	for _, s := range b.in.Packs {
		for _, n := range s.Files("entity/") {
			if !strings.HasSuffix(n, ".json") {
				continue
			}
			var f struct {
				CE struct {
					Description struct {
						Identifier string            `json:"identifier"`
						Textures   map[string]string `json:"textures"`
						Geometry   map[string]string `json:"geometry"`
						Animations map[string]string `json:"animations"`
						Effects    json.RawMessage   `json:"particle_effects"`
						Scripts    json.RawMessage   `json:"scripts"`
						RC         []json.RawMessage `json:"render_controllers"`
					} `json:"description"`
				} `json:"minecraft:client_entity"`
			}
			if !s.readJSON(n, &f) {
				continue
			}
			d := f.CE.Description
			if d.Identifier == "" || strings.HasPrefix(d.Identifier, "minecraft:") || b.in.Want != nil && !b.in.Want(d.Identifier) {
				continue
			}
			def := &entityDef{id: d.Identifier, textures: d.Textures, geometry: d.Geometry, animations: d.Animations, renderControllers: d.RC}
			if len(d.Effects) > 0 {
				_ = json.Unmarshal(d.Effects, &def.effects)
			}
			if len(d.Scripts) > 0 {
				_ = json.Unmarshal(d.Scripts, &def.scripts) // a script section of another shape: no animation
			}
			defs[d.Identifier] = def
		}
	}
	if len(defs) == 0 {
		return
	}
	ids := make([]string, 0, len(defs))
	for id := range defs {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	// Geometry and texture first (the builder is not safe to use from the workers).
	var work []*entityOut
	animated := false
	for _, id := range ids {
		d := defs[id]
		geoID, texPath := pick(d.geometry), pick(d.textures)
		g := b.geos[geoID]
		if g == nil {
			// A vanilla shape: a Java entity stands in, or the shape's own geometry is used.
			vg, ok := b.vanillaShape(d, geoID, &texPath)
			if !ok {
				b.res.Stats.miss("entity %s: geometry %q not found", id, geoID)
				continue
			}
			if vg == nil {
				continue
			}
			g = vg
		}
		tex, ok := b.texture("item", texPath)
		if !ok {
			b.res.Stats.miss("entity %s: texture %q not found", id, texPath)
			continue
		}
		o := &entityOut{def: d, geo: g, tex: tex}
		b.entityVariants(o, texPath)
		work = append(work, o)
		animated = animated || len(d.scripts.Animate) > 0 || len(d.scripts.Scale) > 0
	}
	var lib *anim.Library
	if animated {
		lib = animLibrary(b.in.Packs)
	}
	maxParts := b.in.MaxParts
	if maxParts <= 0 {
		maxParts = anim.MaxParts
	}
	workers := b.workers()
	var wg sync.WaitGroup
	next := make(chan *entityOut)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for o := range next {
				buildEntity(o, lib, maxParts, b.in.FullParts)
			}
		}()
	}
	for _, o := range work {
		next <- o
	}
	close(next)
	wg.Wait()

	for _, o := range work {
		id := o.def.id
		if o.err != "" {
			b.res.Stats.miss("entity %s: %s", id, o.err)
			continue
		}
		safe := b.safeName("entity", id)
		look := entityLook{tex: o.tex.id, tint: b.in.Hurtable == nil}
		if b.in.Hurtable != nil && b.in.Hurtable(id) {
			look.hurt = b.hurtTexture(o.tex.id)
		}
		if b.in.EntityIcons {
			// Seen from the front left above, as blocks are in a slot, and big; a wide model may
			// leave its slot.
			k := r3(min(1.5*o.ent.Scale, 4))
			o.whole["display"] = map[string]any{"gui": map[string]any{"rotation": []float64{30, 45, 0}, "scale": []float64{k, k, k}}}
		}
		e := o.ent
		if !b.in.PartsOnly || o.one || len(o.plan) == 0 {
			item := map[string]any{"model": b.entityModel("entity/"+safe, o.whole, look)}
			if b.in.EntityIcons {
				item["oversized_in_gui"] = true
			}
			b.json("assets/"+Namespace+"/items/entity/"+safe+".json", item)
			e.Model = Namespace + ":entity/" + safe
		}
		e.Name = b.lang["entity."+id+".name"]
		if o.src != nil {
			// One item definition for all of an entity's parts: the part is picked by the
			// item's custom model data (its first float is the part's number). A definition
			// per part would be one more file per part, and a zip pays about 200 bytes for a
			// file before its content.
			if o.one {
				o.plan[0].Model = e.Model // its one part is the whole model
			} else if len(o.plan) > 0 {
				item := "entity/" + safe + "/parts"
				entries := make([]any, 0, len(o.plan))
				for i := range o.plan {
					m := b.entityModel(fmt.Sprintf("entity/%s/p%d", safe, i), o.parts[i], look)
					entries = append(entries, map[string]any{"threshold": i, "model": m})
					o.plan[i].Model, o.plan[i].Index = Namespace+":"+item, i
				}
				b.json("assets/"+Namespace+"/items/"+item+".json", map[string]any{"model": map[string]any{
					"type": "minecraft:range_dispatch", "property": "minecraft:custom_model_data", "index": 0, "entries": entries,
				}})
			}
			e.Anim = anim.NewModel(o.plan[:len(o.plan)-o.full], o.src, lib)
			if o.full > 0 {
				e.Anim.Full = o.plan[len(o.plan)-o.full:]
				b.res.Stats.FullParts += o.full
			}
			if e.Anim.Moves() {
				b.res.Stats.Animated++
				b.res.Stats.Parts += len(o.plan) - o.full
			}
		}
		for _, n := range sortedKeys(o.def.effects) {
			if _, ok := b.res.Particles.Find(o.def.effects[n]); !ok && o.src != nil {
				b.unplaced = append(b.unplaced, fmt.Sprintf("entity %s: particle effect %s not found, not shown", id, o.def.effects[n]))
			}
		}
		b.variantModels(o, safe, look, &e)
		b.res.Entities[id] = e
		b.res.Stats.Entities++
		o.whole, o.parts = nil, nil
	}
	if lib != nil {
		b.res.Stats.AnimBytes = lib.Compact()
	}
}

// buildEntity makes one entity's models. A panic (a pack shaped in a way nothing here expects)
// costs only this entity.
func buildEntity(o *entityOut, lib *anim.Library, maxParts int, full bool) {
	defer func() {
		if r := recover(); r != nil {
			o.err = fmt.Sprintf("panic: %v", r)
		}
	}()
	g, d := o.geo, o.def
	tw, th := g.texW, g.texH
	if tw <= 0 || th <= 0 {
		tw, th = float64(o.tex.size.X), float64(o.tex.size.Y)
	}
	var plan, fullPlan *anim.Plan
	var rigBones int
	if lib != nil && (len(d.scripts.Animate) > 0 || len(d.scripts.Scale) > 0) && len(g.bones) <= maxEntityAnimBones {
		src := &anim.Source{Animations: d.animations, Animate: d.scripts.Animate, Initialize: d.scripts.Initialize,
			PreAnimation: d.scripts.PreAnimation, Effects: d.effects}
		if s := strings.TrimSpace(string(d.scripts.Scale)); s != "" && s != "null" {
			var str string
			if json.Unmarshal(d.scripts.Scale, &str) == nil {
				src.Scale = str
			} else {
				src.Scale = s
			}
		}
		boxes := make([]anim.Box, len(g.bones))
		for i := range g.bones {
			bn := &g.bones[i]
			src.Bones = append(src.Bones, anim.BoneDef{Name: bn.Name, Parent: bn.Parent, Pivot: bn.Pivot, Rotation: bn.Rotation})
			var locs map[string]json.RawMessage
			_ = json.Unmarshal(bn.Locators, &locs)
			for n, raw := range locs {
				l := anim.Locator{Bone: bn.Name}
				if json.Unmarshal(raw, &l.At) != nil {
					var o struct {
						Offset [3]float64 `json:"offset"`
					}
					if json.Unmarshal(raw, &o) != nil {
						continue
					}
					l.At = o.Offset
				}
				if src.Locators == nil {
					src.Locators = map[string]anim.Locator{}
				}
				src.Locators[strings.ToLower(n)] = l
			}
			if bn.NeverRender {
				continue
			}
			for j := range bn.Cubes {
				lo, hi := cubeBox(bn, &bn.Cubes[j])
				bx := &boxes[i]
				if !bx.OK {
					bx.Lo, bx.Hi, bx.OK = lo, hi, true
					continue
				}
				for a := 0; a < 3; a++ {
					bx.Lo[a], bx.Hi[a] = min(bx.Lo[a], lo[a]), max(bx.Hi[a], hi[a])
				}
			}
		}
		rig := anim.Compile(src, lib, nil)
		rigBones = len(rig.Bones)
		if full && maxParts < anim.AllParts {
			plans := anim.MakePlans(rig, boxes, []int{anim.AllParts, maxParts})
			plan, fullPlan = plans[1], plans[0]
			if len(fullPlan.Parts) <= len(plan.Parts) {
				fullPlan = nil // nothing was merged for the budget
			}
		} else {
			plan = anim.MakePlan(rig, boxes, maxParts)
		}
		o.src, o.notes = src, rig.Notes
	}

	// The whole model, in the reference pose when there is one.
	var els []element
	for i := range g.bones {
		bn := &g.bones[i]
		if bn.NeverRender {
			continue
		}
		t := affine{r: ident}
		if plan != nil && i < rigBones {
			var ok bool
			if t, ok = toAffine(plan.Ref[i]); !ok {
				continue // scaled away in the reference pose
			}
		} else {
			t = g.bindTransform(i)
		}
		els = append(els, boneElements(bn, t)...)
	}
	if len(els) == 0 {
		o.err = "geometry has no cubes"
		return
	}
	k, c := fit(els, true)
	o.whole = modelJSON(els, o.tex.id, tw, th)
	if !hasElements(o.whole) {
		o.err = "geometry has no faces"
		return
	}
	o.ent = Entity{Scale: 1 / k, Translation: [3]float64{-c[0] / 16, c[1] / 16, -c[2] / 16}}
	if plan == nil {
		return
	}
	moves := false
	defer func() {
		if !moves { // nothing an animation moves: the whole model does
			o.parts, o.plan, o.full, o.one = nil, nil, 0, false
		}
	}()
	sets := [][]anim.PartPlan{plan.Parts}
	if fullPlan != nil {
		sets = append(sets, fullPlan.Parts)
	}
	for si, set := range sets {
		before := len(o.plan)
		partModels(o, g, set, tw, th, &moves)
		if si == 1 {
			o.full = len(o.plan) - before
		}
	}
	if len(o.parts) == 1 && o.plan[0].Bone >= 0 {
		o.onePart(g, plan.Ref[o.plan[0].Bone])
	}
}

// onePart makes the whole model the entity's only part: the same cubes about the part's pivot,
// which the whole's display puts where the reference pose ref has them. The two are then one file.
func (o *entityOut) onePart(g *geometry, ref anim.Xform) {
	w, _ := o.whole["elements"].([]any)
	p, _ := o.parts[0]["elements"].([]any)
	b := &g.bones[o.plan[0].Bone]
	if len(w) != len(p) || ref.S[0] != ref.S[1] || ref.S[0] != ref.S[2] {
		return
	}
	ps := anim.PoseOf(ref, [3]float64{-b.Pivot[0], b.Pivot[1], b.Pivot[2]}, o.plan[0].K)
	o.ent.Scale, o.ent.Rotation = float64(ps.S[0]), ps.Q
	for a := range 3 {
		o.ent.Translation[a] = float64(ps.T[a])
	}
	o.whole, o.one = o.parts[0], true
}

// entityLook is how an entity's models are coloured: their texture, its red version ("" for an
// entity that cannot be hurt) and whether they take a tint.
type entityLook struct {
	tex, hurt string
	tint      bool
}

// entityShape is a model entityModel wrote.
type entityShape struct {
	name, tex, display string
}

// entityModel writes a model made by modelJSON under name and returns the item definition's entry
// for it. Many entities are one shape in several colours, and parts of one are often alike: a
// shape is written once, and the next model with it is a child of the first that only changes the
// texture (or no file at all, if that is the same too).
func (b *builder) entityModel(name string, model map[string]any, look entityLook) map[string]any {
	if look.tint {
		tintFaces(model)
	}
	els, _ := json.Marshal(model["elements"])
	display := ""
	if d, ok := model["display"]; ok {
		j, _ := json.Marshal(d)
		display = string(j)
	}
	sum := sha1.Sum(els)
	first, ok := b.shapes[string(sum[:])]
	switch {
	case !ok:
		if b.shapes == nil {
			b.shapes = map[string]entityShape{}
		}
		b.shapes[string(sum[:])] = entityShape{name, look.tex, display}
		b.json("assets/"+Namespace+"/models/"+name+".json", model)
	case first.tex == look.tex && (display == "" || first.display == display):
		name = first.name
	default:
		child := map[string]any{"parent": Namespace + ":" + first.name}
		if first.tex != look.tex {
			child["textures"] = map[string]string{"0": look.tex}
		}
		if display != "" && first.display != display {
			child["display"] = model["display"]
		}
		b.json("assets/"+Namespace+"/models/"+name+".json", child)
	}
	if look.tint {
		return tintedModel(Namespace + ":" + name)
	}
	m := map[string]any{"type": "minecraft:model", "model": Namespace + ":" + name}
	if look.hurt == "" {
		return m
	}
	b.json("assets/"+Namespace+"/models/"+name+"_hurt.json", map[string]any{
		"parent": Namespace + ":" + name, "textures": map[string]string{"0": look.hurt}})
	return map[string]any{"type": "minecraft:condition", "property": "minecraft:custom_model_data", "index": 0,
		"on_true": map[string]any{"type": "minecraft:model", "model": Namespace + ":" + name + "_hurt"}, "on_false": m}
}

// partModels makes the models of a set of parts.
func partModels(o *entityOut, g *geometry, set []anim.PartPlan, tw, th float64, moves *bool) {
	for _, pp := range set {
		var piv [3]float64
		if pp.Bone >= 0 {
			piv = [3]float64{-g.bones[pp.Bone].Pivot[0], g.bones[pp.Bone].Pivot[1], g.bones[pp.Bone].Pivot[2]}
		}
		var pels []element
		for j, m := range pp.Members {
			t, ok := toAffine(pp.Rel[j])
			if !ok {
				continue
			}
			// The part's pivot goes to the origin (and from there to the model's centre).
			t.t = [3]float64{t.t[0] - piv[0], t.t[1] - piv[1], t.t[2] - piv[2]}
			pels = append(pels, boneElements(&g.bones[m], t)...)
		}
		far := 0.0
		for _, e := range pels {
			for a := 0; a < 3; a++ {
				far = max(far, math.Abs(e.from[a]), math.Abs(e.to[a]))
			}
		}
		pk := 1.0
		if far > 23.9 {
			pk = 23.9 / far
		}
		for i := range pels {
			e := &pels[i]
			for a := 0; a < 3; a++ {
				e.from[a], e.to[a], e.origin[a] = 8+pk*e.from[a], 8+pk*e.to[a], 8+pk*e.origin[a]
				if e.from[a] > e.to[a] {
					e.from[a], e.to[a] = e.to[a], e.from[a]
				}
			}
		}
		if len(pels) == 0 {
			continue
		}
		model := modelJSON(pels, o.tex.id, tw, th)
		if !hasElements(model) {
			continue // cubes without a face to draw (a client refuses a model with no elements)
		}
		o.parts = append(o.parts, model)
		*moves = *moves || pp.Bone >= 0
		o.plan = append(o.plan, anim.Part{Bone: pp.Bone, K: pk})
	}
}

// toAffine is an animation transform as the converter's affine (its scale taken as uniform).
// ok is false for a scale of (nearly) 0: nothing to draw.
func toAffine(x anim.Xform) (affine, bool) {
	s := x.Uniform()
	if s < 1e-4 || math.IsNaN(s) || math.IsInf(s, 0) {
		return affine{}, false
	}
	return affine{r: mat3(x.R), t: x.T, s: s}, true
}

// bindTransform is bone i's model transform in the geometry's bind pose.
func (g *geometry) bindTransform(i int) affine {
	byName := map[string]int{}
	for j := range g.bones {
		byName[strings.ToLower(g.bones[j].Name)] = j
	}
	t := affine{r: ident}
	var chain []int
	for j, depth := i, 0; depth < 64; depth++ {
		chain = append(chain, j)
		p, ok := byName[strings.ToLower(g.bones[j].Parent)]
		if !ok || p == j {
			break
		}
		j = p
	}
	for k := len(chain) - 1; k >= 0; k-- {
		b := &g.bones[chain[k]]
		t = t.then(rotAbout([3]float64{-b.Pivot[0], b.Pivot[1], b.Pivot[2]}, javaRot(b.Rotation)))
	}
	return t
}

// pick is a client entity map's "default" entry, else its first by key.
func pick(m map[string]string) string {
	if v, ok := m["default"]; ok {
		return v
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return ""
	}
	return m[keys[0]]
}

// hasElements reports whether a model made by modelJSON draws anything.
func hasElements(model map[string]any) bool {
	l, _ := model["elements"].([]any)
	return len(l) > 0
}

// Entity models can be coloured by the bridge (the red flash of a hurt mob): every face has
// tint index 0, and the item definition takes that tint from the item's custom model data
// (its first colour; white, which changes nothing, when the item has none).

// tintFaces gives every face of a model made by modelJSON tint index 0.
func tintFaces(model map[string]any) {
	els, _ := model["elements"].([]any)
	for _, el := range els {
		m, _ := el.(map[string]any)
		faces, _ := m["faces"].(map[string]any)
		for _, f := range faces {
			if fm, ok := f.(map[string]any); ok {
				fm["tintindex"] = 0
			}
		}
	}
}

// maxHurtPixels is the biggest texture that gets a red copy: a bigger one is a sign or a logo (its
// frames in one strip), and the client keeps the copy in its item sheet, megabytes each.
const maxHurtPixels = 512 * 512

// hurtTexture is the texture tex (made by the converter) with red over every colour, "" if it
// cannot be read.
func (b *builder) hurtTexture(tex string) string {
	ns, p, _ := strings.Cut(tex, ":")
	file := "assets/" + ns + "/textures/" + p
	if _, ok := b.files[file+"_hurt.png"]; ok {
		return tex + "_hurt"
	}
	data, _ := b.file(file + ".png")
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds().Dx()*img.Bounds().Dy() > maxHurtPixels {
		return ""
	}
	out := image.NewNRGBA(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
	for y := range out.Rect.Dy() {
		for x := range out.Rect.Dx() {
			c := color.NRGBAModel.Convert(img.At(img.Bounds().Min.X+x, img.Bounds().Min.Y+y)).(color.NRGBA)
			c.R, c.G, c.B = uint8(140+int(c.R)*45/100), uint8(int(c.G)*45/100), uint8(int(c.B)*45/100)
			out.SetNRGBA(x, y, c)
		}
	}
	var w bytes.Buffer
	if (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&w, out) != nil {
		return ""
	}
	b.smallLater(file+"_hurt.png", w.Bytes())
	return tex + "_hurt"
}

// tintedModel is an item definition's model entry for a tintable model.
func tintedModel(id string) map[string]any {
	return map[string]any{"type": "minecraft:model", "model": id,
		"tints": []any{map[string]any{"type": "minecraft:custom_model_data", "index": 0, "default": 16777215}}}
}

// animLibrary is the packs' animation and animation controller files.
func animLibrary(packs []*Source) *anim.Library {
	lib := anim.NewLibrary()
	for _, s := range packs {
		for _, dir := range []string{"animations/", "animation_controllers/"} {
			for _, n := range s.Files(dir) {
				if f, ok := s.File(n); ok && strings.HasSuffix(n, ".json") {
					lib.AddFile(n, stripJSON(f))
				}
			}
		}
	}
	return lib
}

// entityVariants finds the other skins of an entity, as its first render controller picks them
// by q.variant or q.mark_variant.
func (b *builder) entityVariants(o *entityOut, def string) {
	paths, index := b.entityTextures(o.def)
	by := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(index), "q.", "query."))
	switch by {
	case "query.variant":
		by = "variant"
	case "query.mark_variant":
		by = "mark_variant"
	default:
		return
	}
	for i, p := range paths {
		if p == "" || p == def {
			continue
		}
		t, ok := b.texture("item", p)
		if !ok || t.size != o.tex.size || t.id == o.tex.id {
			continue
		}
		if o.vars == nil {
			o.vars = map[int]texInfo{}
		}
		o.vars[i] = t
	}
	if len(o.vars) > 0 {
		o.varBy = by
	}
}

// variantModels writes the models of an entity's other skins: each a model with the default's
// shape and the skin's texture (a few bytes: entityModel makes it a child of the default's), and
// item definitions like the default's.
func (b *builder) variantModels(o *entityOut, safe string, look entityLook, e *Entity) {
	if len(o.vars) == 0 {
		return
	}
	suffix := map[string]string{} // texture -> suffix
	e.VariantBy, e.Variants = o.varBy, map[int]string{}
	keys := make([]int, 0, len(o.vars))
	for v := range o.vars {
		keys = append(keys, v)
	}
	slices.Sort(keys)
	for _, v := range keys {
		t := o.vars[v]
		if sfx, ok := suffix[t.id]; ok {
			e.Variants[v] = sfx
			continue
		}
		sfx := "_v" + strconv.Itoa(len(suffix)+1)
		suffix[t.id] = sfx
		e.Variants[v] = sfx
		vl := entityLook{tex: t.id, tint: look.tint}
		if e.Model != "" && o.whole != nil {
			b.json("assets/"+Namespace+"/items/entity/"+safe+sfx+".json", map[string]any{"model": b.entityModel("entity/"+safe+sfx, o.whole, vl)})
		}
		if !o.one && len(o.plan) > 0 && o.src != nil && len(o.parts) == len(o.plan) {
			entries := make([]any, 0, len(o.plan))
			for i := range o.plan {
				entries = append(entries, map[string]any{"threshold": i, "model": b.entityModel(fmt.Sprintf("entity/%s/p%d%s", safe, i, sfx), o.parts[i], vl)})
			}
			b.json("assets/"+Namespace+"/items/entity/"+safe+"/parts"+sfx+".json", map[string]any{"model": map[string]any{
				"type": "minecraft:range_dispatch", "property": "minecraft:custom_model_data", "index": 0, "entries": entries,
			}})
		}
	}
}
