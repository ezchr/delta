package javapack

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/flate"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ezchr/delta/bedrockpack/anim"
	"github.com/ezchr/delta/bedrockpack/particles"
)

// Version changes when the converter's output changes (part of the conversion cache key).
const Version = 28

// The resource pack formats of Java 26.2 (88) to 26.4 (104), and of 1.21.4 (46), the oldest client
// whose item definitions can do what the converted ones do (Input.OldClients).
const (
	minFormat = 88
	maxFormat = 104
	oldFormat = 46
)

// Namespace is the Java namespace the converted assets live in.
const Namespace = "delta"

// The menu sizes (Input.MenuSize).
const (
	MenuSmall    = "small"
	MenuOriginal = "original"
)

// Input is what a conversion needs.
type Input struct {
	// Packs in the order the server's stack applies them: later packs win.
	Packs []*Source
	// Items are the server's custom items (ItemRegistry entries with components).
	Items []Item
	// Blocks are the server's custom blocks (StartGame's block list).
	Blocks []Block
	// Slots are the free Java block states custom blocks may be drawn on, in order of preference
	// (see Candidates).
	Slots []Slot
	// MaxParts is the most displays an animated entity is split into (0: anim.MaxParts;
	// anim.AllParts: a part for every bone that moves).
	MaxParts int
	// FullParts also makes the full-detail part set (a part for every bone that moves) of the
	// entities MaxParts merges: Entity.Anim.Full.
	FullParts bool
	// FormIcons adds the font of the form icons (icons.go): a glyph for every texture a form's
	// button could name.
	FormIcons bool
	// IconWants are the sizes the client's own textures were wanted at on drawn screens beyond the
	// ones laid out here ("file|size|lift", DrawAtlas.Wants: what the server's forms showed); only
	// those and the laid-out ones get a font of their size (each is a font provider the client loads).
	IconWants []string
	// PicWants are the packs' own pictures servers' forms named and sizes they were drawn at with
	// no glyphs of their own ("texture|w|h", DrawAtlas.PicWants): made at those sizes.
	PicWants []string
	// MenuSize makes the drawn screens' pictures for one of the two sizes a player chooses
	// (DrawData.Small): MenuSmall or MenuOriginal; "" for both. The client keeps every picture
	// decoded, so a pack for one size takes much less of its memory.
	MenuSize string
	// FineOffsets puts the screens' pictures on every pixel of a line, as on Bedrock, with the
	// picture sheets in all 18 fonts. Off (the default), a piece of a picture sits on every 2nd
	// pixel (a pixel higher than on Bedrock at most) and half the fonts hold the sheets: the
	// client keeps a decoded copy of a sheet for every font that lists it.
	FineOffsets bool
	// DrawScreens adds the fonts that draw the packs' own form screens (uidraw_pack.go).
	DrawScreens bool
	// GameUI is the game's own resource pack (its ui/ and textures/ui/ folders), which packs'
	// screens build on and change; nil leaves out screens that use the game's controls.
	GameUI *Source
	// Want, if set, says which custom entities are converted.
	Want func(id string) bool
	// JavaItem, if set, is the Java item of a Bedrock item ("" none): items a pack's HUD draws.
	JavaItem func(id string) string
	// OldClients makes the pack for clients older than 26.2 (1.21.4 and up, behind a version
	// translating proxy) instead of for 26.2 to 26.4: the same files, another pack.mcmeta.
	OldClients bool
	// PartsOnly leaves out the model of the whole mob for an entity drawn as its moving parts
	// (Entity.Model is then ""): for a caller that shows the parts standing still instead.
	PartsOnly bool
	// EntityIcons gives every entity's whole model a "gui" display transform, so its item model
	// can be a menu icon too.
	EntityIcons bool
	// Hurtable says which entities can be hurt. If it is set, those get a second version of their
	// item models, red over every colour as the game's own hurt flash, shown while the item's
	// custom model data has its first flag set, and no entity model takes a tint. Without it every
	// entity model takes one (tintedModel), which can only take colours away: a blue entity turns
	// nearly black in it.
	Hurtable func(id string) bool
	// Files are Java pack files put over the converted ones (path in the zip -> content): a model,
	// texture or item definition made by hand for Java wins over the converted one.
	Files map[string][]byte
	// Description is the pack's description line.
	Description string
}

// Item is a custom item definition.
type Item struct {
	ID   string
	Data map[string]any // the ItemRegistry entry's data ({"components": ...})
}

// Block is a custom block definition.
type Block struct {
	Name  string
	Props map[string]any // the BlockEntry's properties ({"components": ..., "permutations": ...})
}

// Entity is how a custom entity is drawn: the item model an item_display shows and the display
// transformation that puts it where the Bedrock model is (see geometry.go for the axes).
type Entity struct {
	Model       string     // item_model id
	Scale       float64    // display scale (the model was shrunk by 1/Scale to fit Java's box)
	Translation [3]float64 // display translation, blocks
	Rotation    [4]float32 // display left rotation, a quaternion x y z w (all 0: none)
	Name        string     // the lang name ("" if none)
	// Anim is set for an entity whose file has scripts: its rig (scripts.scale, animations) and,
	// when animations move it, the per-part models (Anim.Moves).
	Anim *anim.Model
	// Variants are the models of the entity's other skins (a render controller's texture array
	// indexed by its variant or mark variant: shiny, gender, forms): VariantBy ("variant" or
	// "mark_variant") -> value -> the suffix its item models have ("" or missing: the default).
	VariantBy string
	Variants  map[int]string
}

// Result is a converted pack.
type Result struct {
	hud  *HudView // the packs' HUD on the engine (HudView)
	Zip  []byte
	SHA1 string // hex

	ItemModels map[string]string // custom item id -> item_model
	ItemNames  map[string]string // custom item id -> display name
	// HiddenRiding are the custom items their pack hides in the hand of a holder who rides: the
	// converted item model does while the stack's custom model data has its first flag set.
	HiddenRiding map[string]bool
	ItemEquip    map[string]Equip  // wearable custom item id -> slot and equipment asset
	Blocks       map[string]int    // custom block name -> index in Input.Slots
	Entities     map[string]Entity // custom entity identifier -> model
	// StandIns are the custom entities shown as a Java entity of their (vanilla) shape.
	StandIns map[string]StandIn
	Lang     map[string]string
	// Particles are the packs' particle effects as Java can show them (particles.Emitters plays
	// them); they need nothing in the pack.
	Particles particles.Set
	// HudMarkers are the texts a pack's own HUD (ui/*.json) looks for in the title, subtitle or
	// action bar: a title holding one is data for that HUD, not text for the player.
	HudMarkers []string
	// HudPanels are the HUD markers whose title the pack writes on screen (less the marker): a
	// sidebar or panel made of a title, which the bridge shows as a Java sidebar.
	HudPanels []string
	// HudSlots are the vanilla title and action bar when a pack moves them to a side as a
	// whole (hudslots.go): every such text is a sidebar.
	HudSlots HudSlots
	// FormScreens are the screens a pack draws for server forms (ui/server_form.json): what the
	// bridge needs to show such a form as text instead of the packed data it carries.
	FormScreens []FormScreen
	// HudOverlay is the packs' HUD controls drawn on Java (hudoverlay.go); nil when there are none.
	HudOverlay *HudOverlay
	// FormIcons are the glyphs of the packs' textures in the icon font, by texture path (lower
	// case, no extension); HasIcons says the pack has that font (see Icon).
	// EntitySounds are the packs' own sounds of entity events (sounds.json entity_sounds): entity
	// id -> event -> sound; the sounds themselves are in the Java pack under their own names.
	EntitySounds map[string]map[string]EntitySound
	FormIcons    map[string]rune
	HasIcons     bool
	// Draw draws the packs' own screens for forms (uidraw_*.go), nil when Input.DrawScreens is
	// off or the packs have none.
	Draw *DrawAtlas
	// Side draws the packs' own scoreboard sidebar (uidraw_side.go), nil when Input.DrawScreens
	// is off or the packs leave the game's. SideMarkers are the texts the packs cut out of the
	// sidebar's title and lines: markers, not for showing.
	Side        *SideAtlas
	SideMarkers []string

	Stats Stats
}

// Stats counts what a conversion made.
type Stats struct {
	Packs, Overrides, Items, Blocks, Entities, LangKeys int
	Equipment, Held                                     int // armour pieces with a layer, 3D held models
	Animated, Parts                                     int // entities with animated parts, and their part models
	FullParts                                           int // part models of the full-detail sets
	Particles                                           int // particle effects
	StandIns                                            int // entities shown as a Java entity of their vanilla shape
	AnimBytes                                           int // animation files kept (compressed) for rigs compiled later
	// The packs' textures with a glyph in the icon font, the glyphs (like pictures share one)
	// and the size of their sheets.
	FormIcons, IconGlyphs, IconBytes int
	Glyphs                           int // characters of the packs' glyph sheets in Java's default font
	EntitiesTook                     time.Duration
	Missing                          []string // what could not be converted (first few)
}

func (s *Stats) miss(format string, a ...any) {
	if len(s.Missing) < 20 {
		s.Missing = append(s.Missing, fmt.Sprintf(format, a...))
	}
}

// Empty reports whether the conversion made nothing worth sending.
func (r *Result) Empty() bool {
	if r.HudOverlay != nil && len(r.HudOverlay.Elems) > 0 {
		return false
	}
	s := r.Stats
	return s.Overrides+s.Items+s.Blocks+s.Entities+s.StandIns+s.LangKeys+s.FormIcons+s.Glyphs == 0 && r.Draw == nil
}

type builder struct {
	flips map[string]flipbook // animated textures by path (flipbook.go)
	picPlaces map[string]map[[3]int]bool // where forms drew the PicWants: w, h, pixels below a line's top
	// variants and seen are the icon variants and picture sizes of the drawn screens (icons.go).
	variants []iconVariant
	seen     map[string]map[[2]int]bool
	rcs      map[string]json.RawMessage   // render controllers by name (vanillashapes.go)
	have     map[int]map[iconVariant]bool // iconHave
	texSame  map[string]texInfo           // textureAt's pictures by their bytes
	iconAdv  map[string]uint8             // advances of the icon font's glyphs, by texture
	in       *Input
	files    map[string][]byte
	res      *Result
	uiLib    *uiLib // the packs' ui files, read by lib()
	// hudOverlayDirs are the pack overlays of the HUD overlay's shaders (hudshader.go).
	hudOverlayDirs []any
	// unplaced are the particle effects without a match, reported after everything else.
	unplaced []string
	// shapes are the entity models written so far by their elements (entityModel).
	shapes map[string]entityShape

	lang        map[string]string
	itemTex     map[string]string            // item_texture.json short name -> path
	terrainTex  map[string]string            // terrain_texture.json short name -> path
	blocksTex   map[string]map[string]string // blocks.json: block -> face (or "*") -> terrain short name
	geos        map[string]*geometry
	texDone     map[string]texInfo // source path + kind -> Java texture
	usedSafe    map[string]bool
	small       map[string][]byte            // files smallPNG makes smaller when packed (smallLater)
	blockStates map[string]map[string]string // Java block -> state key -> model

	attMain   map[string]*attachable   // item -> its attachable
	attSub    map[string][]*attachable // item -> attachables in subpacks
	anims     map[string]map[string]animBone
	equipDone map[string]string // layer|root|path -> equipment texture name
	equipName map[string]string // root|path -> equipment texture name
	itemSafe  map[string]string // item -> its models/item and items/ name
	itemFlat  map[string]bool   // items with a flat icon model
}

type texInfo struct {
	id   string
	size image.Point
}

// Convert builds the Java pack.
func Convert(in *Input) (*Result, error) {
	b := &builder{in: in, files: map[string][]byte{}, lang: map[string]string{},
		itemTex: map[string]string{}, terrainTex: map[string]string{}, blocksTex: map[string]map[string]string{}, geos: map[string]*geometry{},
		texDone: map[string]texInfo{}, usedSafe: map[string]bool{}, blockStates: map[string]map[string]string{},
		equipDone: map[string]string{}, equipName: map[string]string{}, itemSafe: map[string]string{}, itemFlat: map[string]bool{},
		res: &Result{ItemModels: map[string]string{}, ItemNames: map[string]string{}, HiddenRiding: map[string]bool{}, ItemEquip: map[string]Equip{}, Blocks: map[string]int{},
			Entities: map[string]Entity{}, StandIns: map[string]StandIn{}}}
	b.res.Stats.Packs = len(in.Packs)
	packs, game := in.Packs, in.GameUI
	b.res.hud = lazyHudView(func() ([]*Source, *Source) { return packs, game })
	for _, s := range in.Packs {
		b.readLang(s)
		b.readTextureList(s, "textures/item_texture.json", b.itemTex)
		b.readTextureList(s, "textures/terrain_texture.json", b.terrainTex)
		b.readBlocksJSON(s)
		for _, n := range s.Files("models/") {
			if strings.HasSuffix(n, ".json") {
				f, _ := s.File(n)
				parseGeometries(f, b.geos)
			}
		}
		b.readFlipbooks(s)
	}
	resolveParents(b.geos)
	b.particles()
	b.overrides()
	b.readAttachables()
	b.items()
	b.armor()
	b.held()
	b.blocks()
	start := time.Now()
	b.entities()
	b.res.Stats.EntitiesTook = time.Since(start)
	if in.FormIcons {
		b.formIcons()
	}
	b.glyphSheets()
	if in.DrawScreens {
		b.drawScreens()
		b.drawSidebar()
	}
	b.hudOverlay()
	for _, m := range b.unplaced {
		b.res.Stats.miss("%s", m)
	}
	if len(b.lang) > 0 {
		b.json("assets/"+Namespace+"/lang/en_us.json", b.lang)
		b.res.Stats.LangKeys = len(b.lang)
	}
	b.res.Lang = b.lang
	desc := in.Description
	if desc == "" {
		desc = "Bedrock server resources (delta)"
	}
	meta := map[string]any{"description": desc, "min_format": minFormat, "max_format": maxFormat}
	if in.OldClients {
		// Older clients want the two older keys, which newer ones refuse.
		meta = map[string]any{"description": desc, "min_format": oldFormat, "max_format": minFormat, "pack_format": oldFormat,
			"supported_formats": map[string]int{"min_inclusive": oldFormat, "max_inclusive": minFormat}}
	}
	pack := map[string]any{"pack": meta}
	if len(b.hudOverlayDirs) > 0 {
		pack["overlays"] = map[string]any{"entries": b.hudOverlayDirs}
	}
	b.json("pack.mcmeta", pack)
	b.sounds() // sounds.go
	for n, data := range in.Files {
		b.files[n] = data
		delete(b.small, n)
	}
	z, err := b.zip()
	if err != nil {
		return nil, err
	}
	sum := sha1.Sum(z)
	b.res.Zip, b.res.SHA1 = z, hex.EncodeToString(sum[:])
	return b.res, nil
}

// smallLater adds a PNG that smallPNG makes smaller when the zip is packed (on the workers).
func (b *builder) smallLater(name string, png []byte) {
	b.files[name] = png
	if b.small == nil {
		b.small = map[string][]byte{}
	}
	b.small[name] = png
}

// file is a file added so far, as the zip will have it.
func (b *builder) file(name string) ([]byte, bool) {
	data, ok := b.files[name]
	if raw, later := b.small[name]; later && sameBytes(raw, data) {
		data = smallPNG(data)
		b.files[name] = data
		delete(b.small, name)
	}
	return data, ok
}

// sameBytes says whether a and b are the same slice (not just equal bytes): a file smallLater
// added that nothing has replaced since.
func sameBytes(a, b []byte) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

func (b *builder) json(name string, v any) {
	data, _ := json.Marshal(v)
	b.files[name] = data
}

// zip writes the files in name order with a fixed time, so the same input gives the same hash.
// flateWriters are reused: a new one allocates about a megabyte, and a big pack has thousands of
// files.
var flateWriters sync.Pool

func (b *builder) zip() ([]byte, error) {
	names := make([]string, 0, len(b.files))
	for n := range b.files {
		names = append(names, n)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	const date = (2026-1980)<<9 | 1<<5 | 1 // 1 January 2026, in MS-DOS form
	// Files are packed on the workers and written here in name order.
	type packed struct {
		data, body []byte
		err        error
	}
	var failed error
	ordered(b, len(names), func(i int) packed {
		data := b.files[names[i]]
		if raw, ok := b.small[names[i]]; ok && sameBytes(raw, data) {
			data = smallPNG(data)
		}
		if n := names[i]; strings.HasSuffix(n, ".png") || strings.HasSuffix(n, ".ogg") {
			// Compressed already: deflating them again gains next to nothing and cost Cobblemon's
			// conversion a fifth of its time.
			return packed{data: data, body: data}
		}
		var out bytes.Buffer
		fw, _ := flateWriters.Get().(*flate.Writer)
		if fw == nil {
			var err error
			if fw, err = flate.NewWriter(&out, flate.BestCompression); err != nil {
				return packed{err: err}
			}
		} else {
			fw.Reset(&out)
		}
		_, err := fw.Write(data)
		if cerr := fw.Close(); err == nil {
			err = cerr
		}
		flateWriters.Put(fw)
		return packed{data: data, body: out.Bytes(), err: err}
	}, func(i int, p packed) {
		if failed != nil {
			return
		}
		if p.err != nil {
			failed = p.err
			return
		}
		data := p.data
		// Sizes in the header: no data descriptor after each file, and no second time field, 34
		// bytes a file that a pack of many small models would pay for nothing.
		h := &zip.FileHeader{Name: names[i], Method: zip.Deflate, CRC32: crc32.ChecksumIEEE(data),
			UncompressedSize64: uint64(len(data))}
		h.ModifiedDate, h.ModifiedTime = date, 0
		body := p.body
		if len(body) >= len(data) {
			h.Method, body = zip.Store, data
		}
		h.CompressedSize64 = uint64(len(body))
		w, err := zw.CreateRaw(h)
		if err == nil {
			_, err = w.Write(body)
		}
		failed = err
	})
	if failed != nil {
		return nil, failed
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// readLang merges a pack's en_US.lang ("key=value", "##" comments, tab comments after values).
func (b *builder) readLang(s *Source) {
	data, ok := s.File("texts/en_US.lang")
	if !ok {
		return
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimPrefix(sc.Text(), "\xef\xbb\xbf")
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) == "" {
			continue
		}
		if i := strings.Index(v, "\t#"); i >= 0 {
			v = v[:i]
		}
		b.lang[strings.TrimSpace(k)] = strings.TrimRight(v, " \t\r")
	}
}

// readTextureList merges item_texture.json / terrain_texture.json (short name -> texture path).
func (b *builder) readTextureList(s *Source, name string, into map[string]string) {
	var f struct {
		TextureData map[string]struct {
			Textures json.RawMessage `json:"textures"`
		} `json:"texture_data"`
	}
	if !s.readJSON(name, &f) {
		return
	}
	for k, v := range f.TextureData {
		if p := firstTexturePath(v.Textures); p != "" {
			into[k] = p
		}
	}
}

// firstTexturePath reads a "textures" value: a path, a list of paths (variants: the first), an
// object with "path", or a list of those.
func firstTexturePath(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil {
		for _, e := range list {
			if p := firstTexturePath(e); p != "" {
				return p
			}
		}
		return ""
	}
	var obj struct {
		Path     string          `json:"path"`
		Variants json.RawMessage `json:"variations"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		if obj.Path != "" {
			return obj.Path
		}
		if len(obj.Variants) > 0 {
			return firstTexturePath(obj.Variants)
		}
	}
	return ""
}

// findTexture finds a texture by Bedrock path (without extension) in the packs, the last pack
// first. It returns the file and whether it is a TGA.
func (b *builder) findTexture(p string) ([]byte, bool, bool) {
	p = strings.TrimSuffix(strings.TrimPrefix(p, "/"), ".png")
	p = strings.TrimSuffix(p, ".tga")
	for i := len(b.in.Packs) - 1; i >= 0; i-- {
		s := b.in.Packs[i]
		if f, ok := s.File(p + ".png"); ok {
			return f, false, true
		}
		if f, ok := s.File(p + ".tga"); ok {
			return f, true, true
		}
	}
	return nil, false, false
}

var unsafeChars = regexp.MustCompile(`[^a-z0-9/._-]+`)

// safeName turns an identifier into a unique Java resource path ("example:void_scythe" ->
// "example/void_scythe").
func (b *builder) safeName(kind, id string) string {
	s := strings.ToLower(strings.ReplaceAll(id, ":", "/"))
	s = unsafeChars.ReplaceAllString(s, "_")
	s = strings.Trim(strings.ReplaceAll(s, "..", "_"), "/")
	if s == "" {
		s = "x"
	}
	base, n := s, 2
	for b.usedSafe[kind+"|"+s] {
		s = fmt.Sprintf("%s_%d", base, n)
		n++
	}
	b.usedSafe[kind+"|"+s] = true
	return s
}

// texture adds the texture at Bedrock path p under assets/delta/textures/<dir>/ and returns
// its Java id ("delta:item/example/void_scythe").
func (b *builder) texture(dir, p string) (texInfo, bool) { return b.textureAt(dir, "", p) }

// textureAt is texture for a path looked up in a subpack (root, "subpacks/<name>/") first.
func (b *builder) textureAt(dir, root, p string) (texInfo, bool) {
	key := dir + "|" + root + "|" + strings.ToLower(p)
	if t, ok := b.texDone[key]; ok {
		return t, true
	}
	data, tga, ok := b.findTextureIn(root, p)
	if !ok {
		// Not in the packs: a vanilla texture the add-on reuses by its Bedrock name
		// ("nether_star", "book_writable"), which the Java client has under its own name.
		kind := dir
		if java, ok := javaTextureFor(kind, strings.TrimPrefix(strings.ToLower(p), "textures/")); ok {
			t := texInfo{id: "minecraft:" + java, size: image.Point{16, 16}}
			b.texDone[key] = t
			return t, true
		}
		return texInfo{}, false
	}
	png, size, err := toPNG(data, tga)
	if err != nil {
		return texInfo{}, false
	}
	// The same picture under another name is that one: one copy in the client's atlas.
	meta := b.flipMeta(dir, p, size)
	if meta != nil {
		size.Y = size.X // a model's UV is of one frame
	}
	sum := sha1.Sum(append(png[:len(png):len(png)], meta...))
	same := dir + "|" + string(sum[:])
	if t, ok := b.texSame[same]; ok {
		b.texDone[key] = t
		return t, true
	}
	name := strings.TrimPrefix(strings.ToLower(p), "textures/")
	safe := b.safeName("tex/"+dir, name)
	file := "assets/" + Namespace + "/textures/" + dir + "/" + safe + ".png"
	b.smallLater(file, png)
	if meta != nil {
		b.files[file+".mcmeta"] = meta
	}
	t := texInfo{id: Namespace + ":" + dir + "/" + safe, size: size}
	b.texDone[key] = t
	if b.texSame == nil {
		b.texSame = map[string]texInfo{}
	}
	b.texSame[same] = t
	return t, true
}

// overrides copies textures that replace vanilla ones (textures/blocks, textures/items) to their
// Java names.
func (b *builder) overrides() {
	seen := map[string]bool{}
	for i := len(b.in.Packs) - 1; i >= 0; i-- {
		s := b.in.Packs[i]
		for _, kind := range []struct{ from, to string }{{"textures/blocks/", "block"}, {"textures/items/", "item"}} {
			for _, n := range s.Files(kind.from) {
				ext := path.Ext(n)
				if ext != ".png" && ext != ".tga" {
					continue
				}
				rel := strings.TrimSuffix(strings.TrimPrefix(n, kind.from), ext)
				java, ok := javaTextureFor(kind.to, rel)
				if !ok {
					continue
				}
				dst := "assets/minecraft/textures/" + java + ".png"
				if seen[dst] {
					continue
				}
				data, _ := s.File(n)
				png, size, err := toPNG(data, ext == ".tga")
				if err != nil {
					continue
				}
				seen[dst] = true
				b.files[dst] = png
				meta := b.flipMeta(kind.to, strings.TrimSuffix(n, ext), size)
				if meta == nil && tallJava()[java] && isStrip(size) {
					meta = []byte(`{"animation":{}}`) // the game's own animated texture, redrawn
				}
				if meta != nil {
					b.files[dst+".mcmeta"] = meta
				}
				b.res.Stats.Overrides++
			}
		}
	}
}

// items makes an item model per custom item with an icon.
func (b *builder) items() {
	for _, it := range b.in.Items {
		comps, _ := it.Data["components"].(map[string]any)
		props, _ := comps["item_properties"].(map[string]any)
		icon := iconName(comps["minecraft:icon"])
		if icon == "" {
			icon = iconName(props["minecraft:icon"])
		}
		if name := b.itemName(it.ID, comps); name != "" {
			b.res.ItemNames[it.ID] = name
		}
		if icon == "" {
			b.res.Stats.miss("item %s: no icon", it.ID)
			continue
		}
		p, ok := b.itemTex[icon]
		if !ok {
			p = icon // some servers give the path itself
		}
		tex, ok := b.texture("item", p)
		if !ok {
			b.res.Stats.miss("item %s: texture %s not found", it.ID, p)
			continue
		}
		parent := "minecraft:item/generated"
		if truthy(props["hand_equipped"]) || truthy(comps["minecraft:hand_equipped"]) {
			parent = "minecraft:item/handheld"
		}
		safe := b.safeName("item", it.ID)
		b.itemSafe[it.ID], b.itemFlat[it.ID] = safe, true
		b.json("assets/"+Namespace+"/models/item/"+safe+".json", map[string]any{
			"parent": parent, "textures": map[string]any{"layer0": tex.id},
		})
		b.json("assets/"+Namespace+"/items/"+safe+".json", map[string]any{
			"model": map[string]any{"type": "minecraft:model", "model": Namespace + ":item/" + safe},
		})
		b.res.ItemModels[it.ID] = Namespace + ":" + safe
		b.res.Stats.Items++
	}
}

// iconName reads a minecraft:icon value: {"textures": {"default": x}}, {"texture": x} or x.
func iconName(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case map[string]any:
		if s, ok := t["texture"].(string); ok {
			return s
		}
		if m, ok := t["textures"].(map[string]any); ok {
			if s, ok := m["default"].(string); ok {
				return s
			}
			for _, x := range m {
				if s, ok := x.(string); ok {
					return s
				}
			}
		}
		if s, ok := t["textures"].(string); ok {
			return s
		}
	}
	return ""
}

func truthy(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case uint8:
		return t != 0
	case int8:
		return t != 0
	case int32:
		return t != 0
	case int64:
		return t != 0
	case map[string]any:
		return truthy(t["value"])
	}
	return false
}

// itemName is a custom item's name: its display_name component (a lang key or text), else the
// lang's item.<id>.name.
func (b *builder) itemName(id string, comps map[string]any) string {
	if dn, ok := comps["minecraft:display_name"].(map[string]any); ok {
		if v, ok := dn["value"].(string); ok && v != "" {
			if t, ok := b.lang[v]; ok {
				return t
			}
			if t, ok := b.lang[strings.TrimSuffix(v, ".name")+".name"]; ok && strings.HasPrefix(v, "item.") {
				return t
			}
			return v
		}
	}
	for _, k := range []string{"item." + id + ".name", "item." + id, "item." + strings.SplitN(id, ":", 2)[len(strings.SplitN(id, ":", 2))-1] + ".name"} {
		if t, ok := b.lang[k]; ok {
			return t
		}
	}
	return ""
}

// readBlocksJSON reads a pack's blocks.json, where older packs (and many add-ons) name a custom
// block's textures instead of the block's material_instances: "textures" is one terrain texture
// for every face or an object by face ("up", "down", "side", or each side by name).
func (b *builder) readBlocksJSON(s *Source) {
	var f map[string]json.RawMessage
	if !s.readJSON("blocks.json", &f) {
		return
	}
	for name, raw := range f {
		var e struct {
			Textures json.RawMessage `json:"textures"`
		}
		if json.Unmarshal(raw, &e) != nil || len(e.Textures) == 0 {
			continue
		}
		faces := map[string]string{}
		var one string
		var byFace map[string]string
		switch {
		case json.Unmarshal(e.Textures, &one) == nil && one != "":
			faces["*"] = one
		case json.Unmarshal(e.Textures, &byFace) == nil:
			for k, v := range byFace {
				if k == "side" {
					for _, sd := range []string{"north", "south", "west", "east"} {
						if _, ok := byFace[sd]; !ok {
							faces[sd] = v
						}
					}
					continue
				}
				faces[k] = v
			}
		}
		if len(faces) > 0 {
			b.blocksTex[name] = faces
		}
	}
}
