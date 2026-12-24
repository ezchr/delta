package javapack

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/maphash"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg" // .jpg/.jpeg textures (picExts)
	"math"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// The glyphs drawn screens are made of (see uidraw_tree.go for the layout, uidraw_compile.go for
// how a layout becomes the lines of a dialog's text).
//
// A dialog's body is text: lines 9 GUI pixels apart, drawn top to bottom, each glyph in the
// order it comes. Pictures are glyphs of bitmap fonts, and a font says how far above the line's
// baseline its glyphs stand (ascent); the fonts delta:ui0 .. delta:ui17 are the same glyphs, each
// font dy pixels lower than the line's top. A glyph's place across is set with space glyphs of
// any width, back or forward (the technique of Canvas, github.com/Chubbyduck1/Canvas).
//
// The fonts hold:
//
//   - space glyphs, +-1 .. +-512 pixels;
//   - the client's own text glyphs (its ascii and nonlatin_european sheets, pointed at, nothing
//     copied), so text can be put at any height too;
//   - nine-sliced textures, cut in bands of at most one line: for every band a texture can give
//     (its rows from the top border, the middle, the bottom border), the left and the right
//     border's piece. The middle of a nine-slice is one colour across in every row (Bedrock
//     stretches its middle column), so it is drawn with white bars tinted in that colour: bars
//     1 .. 128 pixels wide, of every height and place inside a line, one set per alpha;
//   - other textures at every size the screens draw them at (as far as the controls say without
//     a form), cut in bands like the nine-slices.
//
// Fonts that point at the same sheet load it once each, so the sheets are kept small: bars and
// borders are a few pixels wide and the middle of every nine-slice is a bar.

// DrawAtlas is what the bridge needs to draw the screens of a converted pack.
type DrawAtlas struct {
	lib     *uiLib
	libOnce *sync.Once // set with libFn for an atlas read back from disk (persist.go)
	libFn   func() *uiLib
	// variants are the icon variants the pack has (icons.go); formIcons the icon font's glyphs of
	// the packs' pictures and formIconAdv their advances: a picture no sheet has is drawn with it.
	variants    []iconVariant
	have        map[int]map[iconVariant]bool // the variants each game texture has (iconHave)
	// gameVariants are the variants' numbers in the game textures' fonts (gameFontAt).
	gameVariants map[iconVariant]int
	wantMu      sync.Mutex
	wants       map[string]bool     // variants drawn screens wanted and did not have (Wants)
	picWants    map[string]bool     // the packs' pictures likewise (PicWants)
	bound       map[string]boundRef // pictures bindings pick from folders (uidraw_bound.go)
	fine        bool                // pictures at every pixel (Input.FineOffsets)
	forms       formCache
	boundGroups []boundGroup
	formIcons   map[string]rune
	formIconAdv map[string]uint8
	nine        map[string]*nineInfo
	plain       map[string]*plainInfo
	bars        map[barKey]glyphRef
	alphas      []uint8
	// icons: the pack has the form icon fonts, whose glyphs of the game's own item and block
	// textures stand in for those pictures (they are the client's files, which the pack has no
	// copy of to cut).
	icons bool
	// Stats
	Sheets, Glyphs, Bytes int
}

const (
	uiMaxDY   = 17
	uiRow     = 9
	uiFont    = Namespace + ":ui"
	smallFont = Namespace + ":us"
	largeFont = Namespace + ":ul"
	spaceBase = 0xE000 // +2^i at spaceBase+i, -2^i at spaceBase+16+i
)

// UIFont is the font of the glyphs dy pixels below a line's top.
func UIFont(dy int) string { return uiFont + strconv.Itoa(dy) }

// SmallFont is the small text (6 pixels tall) of delta:ui<dy>'s line: delta:us<dy>. Its glyphs
// sit one pixel lower than the big text's at the same dy.
func SmallFont(dy int) string { return smallFont + strconv.Itoa(dy) }

// LargeFont is the large text (12 pixels tall) of delta:ui<dy>'s line: delta:ul<dy>.
func LargeFont(dy int) string { return largeFont + strconv.Itoa(dy) }

type glyphRef struct {
	r       rune
	advance int // GUI pixels the cursor moves
}

type nineInfo struct {
	sw, sh     int
	l, t, r, b int
	// caps of every band: key = nineKey, the clear rows above it and its source rows
	caps map[string][2]glyphRef
	// mid colour of each source row (RGBA)
	mid []color.NRGBA
	// varied: its middle is not one row and column stretched (uidraw_strip.go)
	varied bool
}

type plainInfo struct {
	sw, sh int
	// sizes: the sizes the picture has glyphs of. The sidebar's (DrawAtlas.fine) are cut in bands
	// of one line from the picture's top (a zero glyph for a clear band); the dialog's are cut at
	// the screen's lines (sharp) and have nothing here.
	sizes map[[2]int][]bandPiece
	// soft are the sizes made with less detail than the picture has (the budgets below).
	soft map[[2]int]bool
	// sharp are pictures cut at the screen's lines for one place each: w, h and the pixels below a
	// line's top they start at. Every piece is drawn from a line's top, so two fonts hold them all
	// (writeUIFonts).
	sharp map[[3]int][]bandPiece
}

func (pi *plainInfo) soften(sz [2]int) {
	if pi.soft == nil {
		pi.soft = map[[2]int]bool{}
	}
	pi.soft[sz] = true
}

// Every font a picture can be drawn with holds its own copy of its sheet in the client's memory. So
// a picture is cut for the places it is drawn at, placeBudget bytes of pixels at most at its full
// detail, and for the places that leaves far off, looseBudget bytes (drawScreens).
const placeBudget = 64 << 20

type barKey struct {
	off, n, logw int
	alpha        uint8
}

// LayoutForm lays out the pack's screen for a form; see uiLib.LayoutForm.
// Laid out forms are kept by their data (a menu opened again with the same data costs nothing);
// the result is shared, so callers do not change it.
func (a *DrawAtlas) LayoutForm(d *DrawData) (*DrawList, bool) {
	if a == nil {
		return nil, false
	}
	key, err := json.Marshal(d) // ItemTexture (json:"-") is the same for every form of this atlas
	if err != nil || d.Side != nil || d.showAll {
		return a.uiLib().LayoutForm(d)
	}
	k := string(key)
	c := &a.forms
	c.Lock()
	if e, ok := c.m[k]; ok {
		c.Unlock()
		return e.dl, e.ok
	}
	c.Unlock()
	dl, ok := a.uiLib().LayoutForm(d)
	c.Lock()
	if c.m == nil || len(c.m) >= 512 {
		c.m = map[string]formCached{}
	}
	c.m[k] = formCached{dl, ok}
	c.Unlock()
	return dl, ok
}

type formCached struct {
	dl *DrawList
	ok bool
}

// formCache is an atlas's laid-out forms, gone with it.
type formCache struct {
	sync.Mutex
	m map[string]formCached
}

type uiGlyph struct {
	img   *image.NRGBA
	scale int // cell height in the font, 0: as the image
	r     rune
}

type atlasBuilder struct {
	next    rune
	from    *atlasBuilder // the one that numbers the glyphs, when not this
	glyphs  map[[2]int][]*uiGlyph // cell size -> glyphs
	byHash  map[string]glyphRef
	cells   map[uint64][]cellRef // add's glyphs by a hash of their pixels
	scratch *image.NRGBA
	flat    map[[2]int][]*uiGlyph // the glyphs of plainInfo.sharp
}

func (ab *atlasBuilder) rune() rune {
	if ab.from != nil {
		return ab.from.rune()
	}
	r := ab.next
	ab.next++
	switch ab.next {
	case 0xF900:
		ab.next = 0x4E00
	case 0xA000:
		ab.next = 0xAC00
	case 0xD7A4:
		// Past the Hangul syllables come the surrogates and the spaces' private use area: a big
		// pack's screens (Cobblemon's, 400k glyphs) go on in the planes above.
		ab.next = 0x10000
	}
	return r
}

// opaqueWidth is how many columns a glyph takes for the client: up to its last column with a
// pixel that is not fully clear.
func opaqueWidth(img *image.NRGBA) int {
	b := img.Bounds()
	for x := b.Max.X - 1; x >= b.Min.X; x-- {
		for y := b.Min.Y; y < b.Max.Y; y++ {
			if img.NRGBAAt(x, y).A != 0 {
				return x - b.Min.X + 1
			}
		}
	}
	return 0
}

// add makes a glyph of a cell (padded to a line's height), the same pixels sharing one.
func (ab *atlasBuilder) add(img *image.NRGBA) (glyphRef, bool) {
	w := opaqueWidth(img)
	if w == 0 {
		return glyphRef{}, false
	}
	// The cell is drawn into a scratch picture and only kept when it is new; the same pixels are
	// found by a hash of them and then compared, not by a key of all the pixels.
	dx := img.Bounds().Dx()
	if ab.scratch == nil || ab.scratch.Bounds().Dx() != dx {
		ab.scratch = image.NewNRGBA(image.Rect(0, 0, dx, uiRow))
	} else {
		clear(ab.scratch.Pix)
	}
	cell := ab.scratch
	draw.Draw(cell, img.Bounds().Sub(img.Bounds().Min), img, img.Bounds().Min, draw.Src)
	h := maphash.Bytes(cellSeed, cell.Pix) ^ uint64(dx)*0x9e3779b97f4a7c15
	for _, c := range ab.cells[h] {
		if c.w == dx && bytes.Equal(c.pix, cell.Pix) {
			return c.ref, true
		}
	}
	ab.scratch = nil
	g := &uiGlyph{img: cell, r: ab.rune()}
	k := [2]int{dx, uiRow}
	ab.glyphs[k] = append(ab.glyphs[k], g)
	ref := glyphRef{g.r, w + 1}
	if ab.cells == nil {
		ab.cells = map[uint64][]cellRef{}
	}
	ab.cells[h] = append(ab.cells[h], cellRef{dx, cell.Pix, ref})
	return ref, true
}

// cellRef is a glyph add made: its cell's width and pixels.
type cellRef struct {
	w   int
	pix []byte
	ref glyphRef
}

var cellSeed = maphash.MakeSeed()

// uiLib is the atlas's packs' UI: made when first needed for an atlas read back from disk.
func (a *DrawAtlas) uiLib() *uiLib {
	if a.libOnce != nil {
		a.libOnce.Do(func() { a.lib = a.libFn() })
	}
	return a.lib
}

// picWants is Input.PicWants by texture.
func (b *builder) picWants() map[string]map[[2]int]bool {
	out := map[string]map[[2]int]bool{}
	for _, w := range b.in.PicWants {
		p := strings.Split(w, "|")
		if len(p) == 4 {
			if d, err := strconv.Atoi(p[3]); err == nil && d >= 0 && d < uiRow {
				x, _ := strconv.Atoi(p[1])
				y, _ := strconv.Atoi(p[2])
				if b.picPlaces == nil {
					b.picPlaces = map[string]map[[3]int]bool{}
				}
				if b.picPlaces[p[0]] == nil {
					b.picPlaces[p[0]] = map[[3]int]bool{}
				}
				b.picPlaces[p[0]][[3]int{x, y, d}] = true
			}
			p = p[:3]
		}
		if len(p) != 3 {
			continue
		}
		x, e1 := strconv.Atoi(p[1])
		y, e2 := strconv.Atoi(p[2])
		if e1 != nil || e2 != nil || x <= 0 || y <= 0 || x > 1024 || y > 1024 {
			continue
		}
		if out[p[0]] == nil {
			out[p[0]] = map[[2]int]bool{}
		}
		out[p[0]][[2]int{x, y}] = true
	}
	return out
}

// looseBudget is how many bytes of pictures are kept at full detail for places no screen or form
// has drawn them at yet.
const looseBudget = 10 << 20

// drawScreens builds the atlas and its fonts when a pack has screens for forms.
func (b *builder) drawScreens() {
	lib := b.lib()
	if (lib.root == "" || !hasOwnScreens(lib)) && lib.npc == nil && lib.croot == "" {
		return
	}
	ab := &atlasBuilder{next: spaceBase + 32, glyphs: map[[2]int][]*uiGlyph{}, byHash: map[string]glyphRef{}}
	at := &DrawAtlas{lib: lib, nine: map[string]*nineInfo{}, plain: map[string]*plainInfo{}, bars: map[barKey]glyphRef{}}
	seen := b.seenSizes()
	sizes, dynamic, boundDirs := staticImageSizesDirs(lib, seenScales(seen))
	scaleList := seenScales(seen)
	staticDirs := map[string]bool{} // the folders the screens' own pictures are in
	for k := range sizes {
		staticDirs[textureDir2(k)] = true
	}
	picWants := b.picWants()
	bigBoundWants(lib, boundDirs, picWants)
	// Picture variants (uv, fill, clip, grayscale, alpha, a control's nine-slice) the screens
	// were seen to draw or forms asked for: made from their textures like pictures of their own.
	vkeys := map[string]bool{}
	for k := range seen {
		vkeys[k] = true
	}
	for k := range picWants {
		vkeys[k] = true
	}
	for k := range lib.sheetGlyphs(seen) {
		vkeys[k] = true
	}
	for k := range frameVariants(lib, seen) {
		vkeys[k] = true
	}
	lib.addVariants(vkeys)
	for k, hs := range seen {
		// A picture the screens were laid out with is made at the sizes it was seen at: the
		// sizes its controls name (at every scale) are for the ones no layout reached.
		if len(hs) > 0 && k != iconBoxKey && k != seenPic {
			sizes[k] = map[[2]int]bool{}
		}
		if sizes[k] == nil {
			sizes[k] = map[[2]int]bool{}
		}
		for sz := range hs {
			sizes[k][sz] = true
		}
	}
	alphaSet := map[uint8]bool{255: true}
	keys := make([]string, 0, len(lib.textures))
	for k := range lib.textures {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	// Each picture is read and scaled on the workers, then cut into glyphs here in key order
	// (the glyphs' characters follow that order), at most a few pictures ahead.
	type prepared struct {
		why   string
		t     *uiTexture
		img   *image.NRGBA
		nine  bool
		unseen bool // no laid-out screen and no form drew it
		sizes [][2]int
		imgs  []*image.NRGBA
		want  map[[2]int]bool // sizes forms drew it at
	}
	prepare := func(key string) *prepared {
		t := lib.textures[key]
		hs, used := sizes[key]
		if t.game && seen[key] == nil && picWants[key] == nil {
			return nil // a picture of the game's no screen was seen to draw and no form named
		}
		// A picture a button may be given (a form's button image: the game's items and blocks,
		// and the packs' own pictures, which servers name too).
		// The packs' own pictures a binding may show (any of a big pack's 10,000: Cobblemon's
		// 427k glyphs) are not made at every size a binding has. Made up front: the ones the
		// screens were laid out with, the ones a binding picks from a folder ('textures/x/' + ...)
		// at that control's sizes, and a picture in a folder the screens' own pictures are in at
		// the bound sizes of its own shape (a form button's picture drawn at its size). Sizes
		// nobody could tell are asked for by forms (Input.PicWants) and made the next time.
		pickable := dynamicTexture(key) && t.game
		buttonPic := len(seen[seenPic]) > 0 && pickable || len(dynamic) > 0 && pickable
		wanted := map[[2]int]bool{}
		for sz := range picWants[key] {
			wanted[sz] = true
		}
		// A folder a binding picks from (Cobblemon's 1,000 Pokémon icons) is not made up front:
		// at the dozens of sizes its controls have, 230,000 glyphs. Those pictures come on
		// request (PicWants).
		for dir, szs := range map[string]map[[2]int]bool{} { // bound folders: uidraw_bound.go
			// The folder's own pictures, not its subfolders' (a binding into
			// 'textures/ui/x/' + name picks a name, not a path).
			if textureDir2(key) == dir && !t.isNine {
				for sz := range szs {
					wanted[sz] = true
				}
			}
		}
		if len(wanted) > 0 {
			if hs == nil {
				hs = map[[2]int]bool{}
			}
			for sz := range wanted {
				hs[sz] = true
			}
			used = true
		}
		shaped := !used && !t.isNine && !t.game && len(dynamic) > 0 && staticDirs[textureDir2(key)]
		if !used && !t.isNine && !buttonPic && !shaped {
			return nil
		}
		img := t.decode()
		if img == nil {
			return nil
		}
		if shaped {
			// A bound size the picture's own size is (a button picture drawn as it is), and that
			// size at the scales screens are shown at.
			sw, sh := img.Bounds().Dx(), img.Bounds().Dy()
			if dynamic[[2]int{sw, sh}] {
				for _, f := range append([]float64{1}, scaleList...) {
					sz := [2]int{scaledDim(sw, f), scaledDim(sh, f)}
					{
						if hs == nil {
							hs = map[[2]int]bool{}
						}
						hs[sz] = true
						used = true
					}
				}
			}
			if !used {
				return nil
			}
		}
		if t.isNine || uniform(img) {
			p := &prepared{t: t, img: img, nine: true}
			if t.isNine && nineVaried(img, t.nine) {
				// Rows and columns that differ in its middle (a slanted end): the picture itself,
				// at the sizes the screens draw it at.
				for _, set := range []map[[2]int]bool{seen[key], picWants[key]} {
					for sz := range set {
						p.sizes = append(p.sizes, sz)
					}
				}
				sort.Slice(p.sizes, func(i, j int) bool {
					return p.sizes[i][1] < p.sizes[j][1] || p.sizes[i][1] == p.sizes[j][1] && p.sizes[i][0] < p.sizes[j][0]
				})
				p.sizes = slices.Compact(p.sizes)
				if len(p.sizes) > 32 {
					p.sizes = p.sizes[:32]
				}
				for _, sz := range p.sizes {
					p.imgs = append(p.imgs, nineResize(img, t.nine, sz[0], sz[1]))
				}
			}
			return p
		}
		all := map[[2]int]bool{}
		for sz := range hs {
			all[sz] = true
		}
		if pickable {
			for sz := range dynamic {
				all[sz] = true
			}
		}
		if buttonPic {
			for sz := range seen[seenPic] {
				all[sz] = true
			}
		}
		why := fmt.Sprintf("static=%d seen=%d wanted=%d shaped=%v button=%v", len(sizes[key]), len(seen[key]), len(wanted), shaped, buttonPic)
		p := &prepared{t: t, img: img, why: why, want: wanted, unseen: len(seen[key]) == 0 && len(wanted) == 0 && !buttonPic}
		sw, sh := img.Bounds().Dx(), img.Bounds().Dy()
		// The sizes a screen was seen to draw it at, or a form wanted, come first, so a cap never drops them; at
		// most 8 sizes, or as many as were seen (up to 32).
		var order, guessed [][2]int
		for sz := range all {
			if seen[key][sz] || wanted[sz] || buttonPic && seen[seenPic][sz] {
				order = append(order, sz)
			} else {
				guessed = append(guessed, sz)
			}
		}
		bySize := func(l [][2]int) {
			sort.Slice(l, func(i, j int) bool { return l[i][1] < l[j][1] || l[i][1] == l[j][1] && l[i][0] < l[j][0] })
		}
		bySize(order)
		bySize(guessed) // in a fixed order too, so the same packs make the same glyphs
		order = append(order, guessed...)
		most := min(32, max(8, len(order)))
		unseen := len(seen[key]) == 0 && len(wanted) == 0 && !buttonPic
		if px := 0; unseen && len(order) > 2 {
			// A big picture no layout reached (a title's logo, 1024 wide at 16 sizes): two sizes to
			// stand in, a form that draws it asks for its own.
			for _, sz := range order {
				px += max(sz[0], sz[1]*sw/sh) * sz[1] * 4
			}
			if px > 1<<18 {
				order = [][2]int{order[len(order)/2], order[len(order)-1]}
			}
		}
		made := map[[2]int]*image.NRGBA{}
		others := 0 // sizes made that no form asked for
		for _, sz := range order {
			w, h := sz[0], sz[1]
			if w <= 0 {
				w = max(1, int(0.5+float64(sw)*float64(h)/float64(sh)))
			}
			// What forms asked for comes on top of the cap: it must not push out a size an earlier
			// conversion had, which a form may have drawn as it was.
			if h < 1 || h > 512 || w > 1024 || !wanted[sz] && others >= most {
				continue
			}
			k := [2]int{w, h}
			if made[k] == nil {
				f := sharpness(img, w, h)
				made[k] = resize(img, w*f, h*f)
				if small := resize(img, w, h); f > 1 && bytes.Equal(resize(small, w*f, h*f).Pix, made[k].Pix) {
					made[k] = small // nothing the smaller one lacks
				}
			}
			p.sizes, p.imgs = append(p.sizes, k), append(p.imgs, made[k])
			if !wanted[sz] {
				others++
			}
		}
		return p
	}
	placed, loosed := placeBudget, looseBudget
	// cuts cuts picture key drawn at sz at the screen's lines: for two of the places the laid-out
	// screens have it at (none: the top and the middle of a line), once more where that leaves a
	// place more than two pixels from every cut, and for every place forms drew it at; with
	// drawn_offsets=18 for all nine. The first three are the same on every conversion, so what a
	// form drew exactly stays exact when later forms add their places. big is the picture at f
	// times sz, small makes it at sz.
	cuts := func(pi *plainInfo, key string, sz [2]int, big *image.NRGBA, f int, small func() *image.NRGBA) {
		var have [uiRow]bool
		var plain *image.NRGBA
		cut := func(d int, budget *int) {
			if have[d] {
				return
			}
			have[d] = true
			im, k := big, f
			if k > 1 && *budget < len(im.Pix) {
				if plain == nil {
					plain = small()
				}
				im, k = plain, 1
				pi.soften(sz)
			} else {
				*budget -= len(im.Pix)
			}
			if pi.sharp == nil {
				pi.sharp = map[[3]int][]bandPiece{}
			}
			pi.sharp[[3]int{sz[0], sz[1], d}] = ab.cutPlace(im, sz[0], sz[1], k, d)
		}
		n := 0
		for d := 0; d < uiRow && n < 2; d++ {
			if lib.places[key][[3]int{sz[0], sz[1], d}] {
				cut(d, &placed)
				n++
			}
		}
		if n == 0 {
			cut(0, &loosed)
			cut(4, &loosed)
		}
		near := func(d int) bool {
			for off := -2; off <= 2; off++ {
				if have[(d+off+uiRow)%uiRow] {
					return true
				}
			}
			return false
		}
		for d := range uiRow {
			if !near(d) {
				cut((d+2)%uiRow, &loosed)
			}
		}
		for d := range uiRow {
			if b.in.FineOffsets {
				cut(d, &loosed)
			} else if b.picPlaces[key][[3]int{sz[0], sz[1], d}] {
				cut(d, &placed)
			}
		}
	}
	ordered(b, len(keys), func(i int) *prepared { return prepare(keys[i]) }, func(i int, p *prepared) {
		key := keys[i]
		if p == nil {
			return
		}
		if p.nine {
			if ni := ab.nine(p.img, p.t); ni != nil {
				at.nine[key] = ni
				for _, c := range ni.mid {
					if c.A != 0 {
						alphaSet[c.A] = true
					}
				}
				ni.varied = p.t.isNine && nineVaried(p.img, p.t.nine)
			}
			pi := &plainInfo{sw: p.img.Bounds().Dx(), sh: p.img.Bounds().Dy(), sizes: map[[2]int][]bandPiece{}}
			for j, sz := range p.sizes {
				if p.imgs[j] != nil {
					cuts(pi, key, sz, p.imgs[j], 1, nil)
					pi.sizes[sz] = []bandPiece{}
				}
			}
			if len(pi.sizes) > 0 {
				at.plain[key] = pi
			}
			return
		}
		pi := &plainInfo{sw: p.img.Bounds().Dx(), sh: p.img.Bounds().Dy(), sizes: map[[2]int][]bandPiece{}}
		for j, sz := range p.sizes {
			im := p.imgs[j]
			cuts(pi, key, sz, im, im.Bounds().Dx()/sz[0], func() *image.NRGBA { return resize(p.img, sz[0], sz[1]) })
			pi.sizes[sz] = []bandPiece{}
		}
		if atlasDebug {
			px := 0
			for _, im := range p.imgs {
				px += len(im.Pix)
			}
			debugCounts = append(debugCounts, debugCount{key, px / 1024, len(p.sizes), p.why + fmt.Sprint(p.sizes)})
		}
		if len(pi.sizes) > 0 {
			at.plain[key] = pi
		}
	})
	// White bars for the middles of nine-slices, one set per alpha.
	for a := range alphaSet {
		at.alphas = append(at.alphas, a)
	}
	sort.Slice(at.alphas, func(i, j int) bool { return at.alphas[i] < at.alphas[j] })
	if len(at.alphas) > 6 {
		at.alphas = at.alphas[len(at.alphas)-6:]
	}
	ab.bars(at)
	at.icons = b.in.FormIcons
	at.variants, at.have, at.gameVariants = b.iconVariants(), b.iconHave(), b.gameVariants
	b.boundPictures(lib, boundDirs, at)
	at.formIcons, at.formIconAdv = b.res.FormIcons, b.iconAdv
	b.writeUIFonts(ab, at)
	b.res.Draw = at
	if atlasDebug {
		sort.Slice(debugCounts, func(i, j int) bool { return debugCounts[i].n > debugCounts[j].n })
		byWhy := map[string]int{}
		for _, d := range debugCounts {
			byWhy[strings.Split(d.why, " ")[0][:6]+fmt.Sprint(strings.Contains(d.why, "shaped=true"), strings.Contains(d.why, "wanted=0"))] += d.n
		}
		fmt.Fprintln(os.Stderr, "ATLAS by reason", byWhy)
		for i, d := range debugCounts {
			if i < 25 {
				fmt.Fprintf(os.Stderr, "ATLAS %s glyphs=%d sizes=%d %s\n", d.key, d.n, d.sizes, d.why)
			}
		}
	}
}

var atlasDebug = os.Getenv("DELTA_ATLAS_DEBUG") != ""

type debugCount struct {
	key      string
	n, sizes int
	why      string
}

var debugCounts []debugCount

// lib is the packs' ui files over the game's, read once.
func (b *builder) lib() *uiLib {
	if b.uiLib == nil {
		b.uiLib = loadUILibOn(b.in.GameUI, b.in.Packs)
	}
	return b.uiLib
}

// decode is the texture's picture, nil when it cannot be read or is too big.
func (t *uiTexture) decode() *image.NRGBA { return t.decodeUpTo(2048) }

// decodeUpTo is decode for a picture of at most side pixels a side.
func (t *uiTexture) decodeUpTo(side int) *image.NRGBA {
	data := t.bytes()
	if !t.tga {
		if c, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || c.Width > side || c.Height > side {
			return nil
		}
	}
	var img image.Image
	var err error
	if t.tga {
		img, err = decodeTGA(data)
	} else {
		img, _, err = image.Decode(bytes.NewReader(data))
	}
	if err != nil || img.Bounds().Dx() > side || img.Bounds().Dy() > side {
		return nil
	}
	n := image.NewNRGBA(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
	draw.Draw(n, n.Bounds(), img, img.Bounds().Min, draw.Src)
	return n
}

// bars makes the white bars of every alpha in at.alphas.
func (ab *atlasBuilder) bars(at *DrawAtlas) {
	for _, a := range at.alphas {
		for off := 0; off < uiRow; off++ {
			for n := 1; off+n <= uiRow; n++ {
				for lw := 0; lw <= 7; lw++ {
					w := 1 << lw
					img := image.NewNRGBA(image.Rect(0, 0, w, uiRow))
					for y := off; y < off+n; y++ {
						for x := 0; x < w; x++ {
							img.SetNRGBA(x, y, color.NRGBA{255, 255, 255, a})
						}
					}
					if g, ok := ab.add(img); ok {
						at.bars[barKey{off, n, lw, a}] = g
					}
				}
			}
		}
	}
}

// hasOwnScreens reports whether the packs change how forms look (not only the game's own files).
func hasOwnScreens(lib *uiLib) bool {
	return lib.root != "" && lib.root != "server_form.long_form" || lib.defs["server_form.long_form"] != nil
}

// dynamicTexture: a texture a form's button may name as its picture.
func dynamicTexture(key string) bool {
	_, _, ok := iconTexture(key + ".png")
	return ok
}

// uniform reports whether every pixel is the same: such a texture is stretched to any size.
func uniform(img *image.NRGBA) bool {
	p := img.Pix
	for i := 4; i+3 < len(p); i += 4 {
		if p[i] != p[0] || p[i+1] != p[1] || p[i+2] != p[2] || p[i+3] != p[3] {
			return false
		}
	}
	return true
}

// nine cuts a nine-slice into the glyphs of its borders for every band it can give.
func (ab *atlasBuilder) nine(img *image.NRGBA, t *uiTexture) *nineInfo {
	sw, sh := img.Bounds().Dx(), img.Bounds().Dy()
	l, tp, r, bt := t.nine[0], t.nine[1], t.nine[2], t.nine[3]
	if !t.isNine {
		l, tp, r, bt = 0, 0, 0, 0
	}
	// A slice with no middle (a 2x2 picture cut at 1): its last column or row before the
	// right or bottom border is the middle.
	if l+r >= sw {
		l = min(l, (sw-1)/2)
		r = min(r, sw-1-l)
	}
	if tp+bt >= sh {
		tp = min(tp, (sh-1)/2)
		bt = min(bt, sh-1-tp)
	}
	if l+r >= sw || tp+bt >= sh {
		return nil
	}
	ni := &nineInfo{sw: sw, sh: sh, l: l, t: tp, r: r, b: bt, caps: map[string][2]glyphRef{}}
	for y := 0; y < sh; y++ {
		ni.mid = append(ni.mid, img.NRGBAAt(l, y))
	}
	for h := 1; h <= tp+bt+2*uiRow+2; h++ {
		for phase := 0; phase < uiRow; phase++ {
			for _, band := range bandsOf(ni, h, phase) {
				key := nineKey(band)
				if _, ok := ni.caps[key]; ok {
					continue
				}
				var caps [2]glyphRef
				for side, cols := range [2][2]int{{0, l}, {sw - r, sw}} {
					if cols[1] <= cols[0] {
						continue
					}
					piece := image.NewNRGBA(image.Rect(0, 0, cols[1]-cols[0], uiRow))
					for i, sy := range band.rows {
						for x := cols[0]; x < cols[1]; x++ {
							piece.SetNRGBA(x-cols[0], band.dy+i, img.NRGBAAt(x, int(sy)))
						}
					}
					if g, ok := ab.add(piece); ok {
						caps[side] = g
					}
				}
				ni.caps[key] = caps
			}
		}
	}
	return ni
}

type uiBand struct {
	row  int    // the line (absolute row) it is drawn on
	dy   int    // pixels below the line's top
	rows []byte // source row of each pixel row
}

// srcRow is the source row of row k of a nine-slice drawn h tall.
func (ni *nineInfo) srcRow(k, h int) int {
	if h < ni.t+ni.b {
		if k < h/2 {
			return min(k, ni.sh-1)
		}
		return max(0, ni.sh-(h-k))
	}
	switch {
	case k < ni.t:
		return k
	case k >= h-ni.b:
		return ni.sh - (h - k)
	}
	return ni.t
}

// nineKey is a band's glyphs in nineInfo.caps: the clear rows above it in its line, and the
// source row of each of its pixel rows.
func nineKey(band uiBand) string { return string([]byte{byte(band.dy)}) + string(band.rows) }

// bandsOf cuts a nine-slice drawn h tall from a line's top + phase into bands of one line each.
func bandsOf(ni *nineInfo, h, phase int) []uiBand {
	var out []uiBand
	k := 0
	row := 0
	dy := phase
	for k < h {
		n := min(uiRow-dy, h-k)
		rows := make([]byte, n)
		for i := range rows {
			rows[i] = byte(ni.srcRow(k+i, h))
		}
		out = append(out, uiBand{row: row, dy: dy, rows: rows})
		k += n
		row++
		dy = 0
	}
	return out
}

// place notes where a laid-out screen has a picture, on the screen at scale f.
func (lib *uiLib) place(im DrawImage, f float64) {
	if lib.places == nil {
		lib.places = map[string]map[[3]int]bool{}
	}
	at := im.at
	im = picture(lib.scaledNine(im.Tex, f), at[0]*f, at[1]*f, at[2]*f, at[3]*f, 0)
	if lib.places[im.Tex] == nil {
		lib.places[im.Tex] = map[[3]int]bool{}
	}
	lib.places[im.Tex][placeKey(im)] = true
}

// seenImageSizes lays the screens out for every text their bindings look for in a form's title
// or text, at each size, and gives the sizes each picture was drawn at.
func seenImageSizes(lib *uiLib, menu string) map[string]map[[2]int]bool {
	seen := map[string]map[[2]int]bool{}
	if lib.gameSrc == nil && len(lib.game) <= len(uiGameServerForm) {
		return seen // no game pack: the packs' own pictures are all made
	}
	add := func(dl *DrawList) {
		if dl == nil {
			return
		}
		addIconBoxes(seen, dl, menu)
		scales := shownScales(dl, menu)
		if seen[scalesKey] == nil {
			seen[scalesKey] = map[[2]int]bool{}
		}
		for _, f := range scales {
			seen[scalesKey][[2]int{int(math.Round(f * 100)), 0}] = true
		}
		for _, im := range dl.Images {
			if seen[im.Tex] == nil {
				seen[im.Tex] = map[[2]int]bool{}
			}
			for _, f := range scales {
				if k := lib.scaledNine(im.Tex, f); k != im.Tex {
					if seen[k] == nil {
						seen[k] = map[[2]int]bool{}
					}
					seen[k][[2]int{scaledDim(im.W, f), scaledDim(im.H, f)}] = true
				}
				seen[im.Tex][[2]int{scaledDim(im.W, f), scaledDim(im.H, f)}] = true
				lib.place(im, f)
			}
		}
	}
	// A router's screens (a title marker such as "§j§l:shop;1") with every text in the body:
	// what a screen shows often depends on both.
	all := uiScreenTexts(lib, 1<<20)
	btns := seenButtons(all)
	var routes, bodies []string
	for _, t := range all {
		if strings.Contains(t, "§j§l:") {
			routes = append(routes, t)
		} else if len(bodies) < 128 {
			bodies = append(bodies, t)
		}
	}
	if len(routes) <= 64 {
		for _, r := range routes {
			for _, body := range bodies {
				dl, _ := lib.layoutAt(&DrawData{Title: r, Body: body, Toggles: map[string]bool{}, Scroll: map[string]int{},
					Buttons: btns, seenAll: true}, 1)
				add(dl)
			}
		}
	}
	for _, text := range append(routes, bodies...) {
		// 0: a form's title, 1: its text, 2: an NPC dialogue, 3-5: a custom form (closed, its
		// dropdown open, its multiselect open)
		for _, kind := range []int{0, 1, 2, 3, 4, 5} {
			asText := kind == 1 || kind == 2
			if kind >= 3 && lib.croot == "" {
				continue
			}
			for _, sc := range []float64{1} {
				d := &DrawData{NPC: kind == 2, Title: text, Toggles: map[string]bool{}, Scroll: map[string]int{},
					Buttons: btns, seenAll: true}
				if asText {
					d.Title, d.Body = "", text
				}
				if kind >= 3 {
					d.Buttons, d.Custom = nil, sampleCustom()
					d.Open = []int{0, 8, 11}[kind-3]
				}
				dl, _ := lib.layoutAt(d, sc)
				if dl == nil {
					continue
				}
				addIconBoxes(seen, dl, menu)
				for _, im := range dl.Images {
					if seen[im.Tex] == nil {
						seen[im.Tex] = map[[2]int]bool{}
					}
					scales := append(append([]float64{1}, smallScales...), bigScales...)
					if menu != "" || strings.HasPrefix(im.Tex, seenPic+"#") {
						scales = shownScales(dl, menu) // big pictures: the scales this screen is shown at
					}
					for _, f := range scales {
						if k := lib.scaledNine(im.Tex, f); k != im.Tex {
							if seen[k] == nil {
								seen[k] = map[[2]int]bool{}
							}
							seen[k][[2]int{scaledDim(im.W, f), scaledDim(im.H, f)}] = true
						}
						seen[im.Tex][[2]int{scaledDim(im.W, f), scaledDim(im.H, f)}] = true
						lib.place(im, f)
					}
				}
			}
		}
	}
	return seen
}

// seenPic is the picture the seen pass gives buttons: the sizes it is drawn at are those of a
// button's picture, which a server names in the form.
const seenPic = "\x00button picture"

// iconBoxKey keeps, in seenImageSizes' result, the boxes the client's own pictures (items,
// blocks, a button's picture) are drawn in at the scales the menu sizes take for that screen.
const iconBoxKey = "\x00icon boxes"

// shownScales are the scales a screen laid out as dl is shown at: 1, the small size's and the
// original size's (a screen's pictures are made at those, not at every scale there is).
// menu is Input.MenuSize.
func shownScales(dl *DrawList, menu string) []float64 {
	if menu == MenuSmall {
		if dl.W <= SmallWidth && dl.H <= SmallHeight {
			return []float64{1}
		}
		return []float64{smallScaleFor(dl)}
	}
	scales := []float64{1, smallScaleFor(dl)}
	if menu == MenuOriginal {
		scales = nil
	}
	for _, sc := range originalScales {
		if fitsOriginal(dl, sc) || sc == originalScales[len(originalScales)-1] {
			scales = append(scales, sc)
			break
		}
	}
	return scales
}

func addIconBoxes(seen map[string]map[[2]int]bool, dl *DrawList, menu string) {
	scales := shownScales(dl, menu)
	for _, im := range dl.Images {
		if im.Tex != seenPic && !dynamicTexture(im.Tex) {
			continue
		}
		if seen[iconBoxKey] == nil {
			seen[iconBoxKey] = map[[2]int]bool{}
		}
		for _, f := range scales {
			seen[iconBoxKey][[2]int{scaledDim(im.W, f), scaledDim(im.H, f)}] = true
		}
	}
}

// seenButtons are the buttons the seen pass lays screens out with. One's text has every code the
// packs' controls look for in a text (texts): what a screen shows only for a marked button (a
// tile, a banner) is seen as well.
func seenButtons(texts []string) []FormButtonIn {
	var marks strings.Builder
	for _, t := range texts {
		if strings.HasPrefix(t, "§") && len(t) <= 24 && marks.Len() < 2048 {
			marks.WriteString(t)
		}
	}
	return []FormButtonIn{{Text: "a", Image: seenPic}, {Text: marks.String() + "§rb", Image: seenPic}, {Text: "c", Image: seenPic}}
}

// uiScreenTexts are the texts the packs' own controls test a form's title or text for (the
// quoted strings of their bindings), and "".
func uiScreenTexts(lib *uiLib, most int) []string {
	set := map[string]bool{"": true}
	for full, d := range lib.defs {
		if lib.game[full] {
			continue
		}
		raw, _ := json.Marshal(d)
		for _, m := range uiQuoted.FindAllStringSubmatch(string(raw), -1) {
			if m[1] != "" {
				set[m[1]] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	if len(out) > most {
		out = out[:most] // "" sorts first and stays
	}
	return out
}

var uiQuoted = regexp.MustCompile(`'([^']*)'`)

// staticImageSizes finds the heights the screens draw each texture at, as far as the controls'
// sizes say it without a form: a number, or a percentage of a parent with a number. Images
// whose texture comes from a binding count under dynamic.
// scalesKey is the entry of seenImageSizes's result that holds the scales its screens are shown
// at (hundredths), for the pictures no layout reached.
const scalesKey = "\x00scales"

// seenScales are the scales the laid-out screens are shown at besides 1; all of them when no
// screen was laid out.
func seenScales(seen map[string]map[[2]int]bool) []float64 {
	if len(seen[scalesKey]) == 0 {
		return append(append([]float64{}, smallScales...), bigScales...)
	}
	var out []float64
	for k := range seen[scalesKey] {
		if k[0] != 100 {
			out = append(out, float64(k[0])/100)
		}
	}
	sort.Float64s(out)
	return out
}

// boundDirRe finds the folder a binding builds a picture's path in ('textures/ui/x/' + ...).
var boundDirRe = regexp.MustCompile(`'(textures/[A-Za-z0-9_./-]*/)'`)

// boundPathRe: a path a binding starts a picture's path with, anywhere in the pack.
var boundPathRe = regexp.MustCompile(`'([A-Za-z0-9_.-]+/[A-Za-z0-9_./-]*)'`)

// boundButtonDir stands for the pictures a form's button may name (boundMatch).
const boundButtonDir = "\x00button"

// boundMatch reports whether the picture key is one a binding of dir picks: a folder's own
// pictures (dir ends in '/': not its subfolders'), the pictures whose path starts with dir, or
// for boundButtonDir the pack's pictures outside textures/ (not entity, model or particle ones).
func boundMatch(key, dir string) bool {
	switch {
	case dir == boundButtonDir:
		if strings.HasPrefix(key, "textures/") {
			return false
		}
		for _, d := range iconSkipDirs {
			if strings.HasPrefix(key, d) || strings.Contains(key, "/"+d) {
				return false
			}
		}
		return true
	case strings.HasSuffix(dir, "/"):
		return textureDir2(key) == dir
	}
	return strings.HasPrefix(key, dir)
}

// staticImageSizes is the sizes the packs' controls name for their pictures; boundDirs those of
// the pictures bindings pick from a folder, by folder.
func staticImageSizes(lib *uiLib, scales []float64) (map[string]map[[2]int]bool, map[[2]int]bool) {
	sizes, dynamic, _ := staticImageSizesDirs(lib, scales)
	return sizes, dynamic
}

func staticImageSizesDirs(lib *uiLib, scales []float64) (map[string]map[[2]int]bool, map[[2]int]bool, map[string]map[[2]int]bool) {
	boundDirs := map[string]map[[2]int]bool{}
	sizes := map[string]map[[2]int]bool{}
	dynamic := map[[2]int]bool{}
	var walk func(d map[string]any, pw, ph float64, depth int)
	walk = func(d map[string]any, pw, ph float64, depth int) {
		if depth > 40 {
			return
		}
		w, h := pw, ph
		if sz, ok := d["size"].([]any); ok && len(sz) == 2 {
			z := func() float64 { return -1 }
			w, _ = dim(sz[0], pw, z, -1)
			h, _ = dim(sz[1], ph, z, -1)
			if pw < 0 {
				if !absoluteDim(sz[0]) {
					w = -1
				}
			}
			if ph < 0 {
				if !absoluteDim(sz[1]) {
					h = -1
				}
			}
		}
		if typ, _ := d["type"].(string); typ == "image" && h > 0 {
			tex, _ := d["texture"].(string)
			bound := strings.HasPrefix(tex, "#") || tex == ""
			sz := [2]int{-1, round(h)}
			if w > 0 {
				sz[0] = round(w)
			}
			if bound {
				// A binding that builds the path from a folder ('textures/ui/x/' + ...): that
				// folder's pictures at this control's sizes (made up front, so a first join shows
				// them whole).
				if raw, err := json.Marshal(d["bindings"]); err == nil {
					var found []string
					for _, m := range boundDirRe.FindAllStringSubmatch(string(raw), -1) {
						found = append(found, strings.ToLower(m[1]))
					}
					// Paths outside textures/ ('pokedrock/ui/' + ..., 'pokedrock/pokede' + ...):
					// the pictures whose path starts so.
					for _, m := range boundPathRe.FindAllStringSubmatch(string(raw), -1) {
						if l := strings.ToLower(m[1]); !strings.HasPrefix(l, "textures/") {
							found = append(found, l)
						}
					}
					// A form button's picture: any picture of the pack outside textures/ (those
					// in it have their form icons).
					if strings.Contains(string(raw), "#form_button_texture") {
						found = append(found, boundButtonDir)
					}
					for _, dir := range found {
						if boundDirs[dir] == nil {
							boundDirs[dir] = map[[2]int]bool{}
						}
						boundDirs[dir][sz] = true // at its own size only: a folder may hold a thousand
					}
				}
				dynamic[sz] = true
				for _, f := range scales {
					dynamic[[2]int{scaledDim(sz[0], f), scaledDim(sz[1], f)}] = true
				}
			} else if !strings.HasPrefix(tex, "$") {
				k := strings.ToLower(trimPicExt(tex))
				if sizes[k] == nil {
					sizes[k] = map[[2]int]bool{}
				}
				// keep_ratio (on by default) draws the picture at its own shape inside the
				// control (SpriteComponent::_drawKeepRatio): made at that size too.
				fit := sz
				if t := lib.textures[k]; t != nil && !t.isNine && sz[0] > 0 && d["keep_ratio"] != false && d["fill"] != true && d["tiled"] == nil {
					if iw, ih, ok := (engineTextures{lib}).Size(k); ok && iw > 0 && ih > 0 {
						s := math.Min(float64(sz[0])/float64(iw), float64(sz[1])/float64(ih))
						fit = [2]int{round(s * float64(iw)), round(s * float64(ih))}
					}
				}
				for _, z := range [][2]int{sz, fit} {
					sizes[k][z] = true
					for _, f := range scales {
						sizes[k][[2]int{scaledDim(z[0], f), scaledDim(z[1], f)}] = true
					}
				}
			}
		}
		controls, _ := d["controls"].([]any)
		for _, c := range controls {
			cm, _ := c.(map[string]any)
			for key, v := range cm {
				child, _ := v.(map[string]any)
				if child == nil {
					continue
				}
				if at := strings.IndexByte(key, '@'); at >= 0 {
					if base, _ := lib.resolved(key[at+1:], 0); base != nil {
						child = mergeDef(base, child)
					}
				}
				walk(child, w, h, depth+1)
			}
		}
	}
	// From the screens' roots: a control no screen shows (a pack's spare definitions, the
	// game's screens no form uses) makes no pictures. A control a factory or a variable names
	// by string is reached through those names below.
	roots := []string{lib.root, lib.croot}
	for full := range lib.defs {
		if lib.game[full] {
			continue
		}
		if raw, err := json.Marshal(lib.defs[full]); err == nil && (strings.Contains(string(raw), "control_ids") || strings.Contains(string(raw), "factory")) {
			roots = append(roots, full)
		}
	}
	if lib.root == "" && lib.croot == "" {
		for full := range lib.defs {
			roots = append(roots, full)
		}
	}
	walked := map[string]bool{}
	for _, full := range roots {
		if full == "" || walked[full] {
			continue
		}
		walked[full] = true
		d, _ := lib.resolved(full, 0)
		walk(d, -1, -1, 0)
	}
	for _, f := range factoryNames(lib) {
		if !walked[f] {
			walked[f] = true
			d, _ := lib.resolved(f, 0)
			walk(d, -1, -1, 0)
		}
	}
	if lib.npc != nil {
		walk(lib.npc, -1, -1, 0)
	}
	return sizes, dynamic, boundDirs
}

func scaledDim(v int, f float64) int {
	if v < 0 {
		return v
	}
	return max(1, round(float64(v)*f))
}

// sheetDef is a sheet of glyphs as a font's provider names it.
type sheetDef struct {
	file   string
	height int // drawn height of a cell
	chars  []string
}

// writeSheets writes the atlas's glyphs as sheets, textures/<prefix><n>.png.
func (b *builder) writeSheets(ab *atlasBuilder, at *DrawAtlas, prefix string) []sheetDef {
	var sheets []sheetDef
	const maxSheet = 1024
	// The sheets are laid out here, drawn and encoded on the workers, and named in order.
	type sheetJob struct {
		cw, ch, drawH, ncols int
		part                 []*uiGlyph
	}
	var jobs []sheetJob
	sizes := make([][2]int, 0, len(ab.glyphs))
	for k := range ab.glyphs {
		sizes = append(sizes, k)
	}
	sort.Slice(sizes, func(i, j int) bool {
		return sizes[i][0] < sizes[j][0] || sizes[i][0] == sizes[j][0] && sizes[i][1] < sizes[j][1]
	})
	for _, k := range sizes {
		cw, ch, gl := k[0], k[1], ab.glyphs[k]
		cols := max(1, maxSheet/cw)
		perSheet := cols * max(1, maxSheet/ch)
		for start := 0; start < len(gl); start += perSheet {
			part := gl[start:min(len(gl), start+perSheet)]
			jobs = append(jobs, sheetJob{cw, ch, uiRow, min(cols, len(part)), part})
		}
	}
	type sheet struct {
		png   []byte
		chars []string
	}
	ordered(b, len(jobs), func(i int) *sheet {
		j := jobs[i]
		nrows := (len(j.part) + j.ncols - 1) / j.ncols
		img := image.NewNRGBA(image.Rect(0, 0, j.ncols*j.cw, nrows*j.ch))
		chars := make([]string, nrows)
		for i, g := range j.part {
			x, y := (i%j.ncols)*j.cw, (i/j.ncols)*j.ch
			draw.Draw(img, image.Rect(x, y, x+j.cw, y+j.ch), g.img, g.img.Bounds().Min, draw.Src)
			chars[i/j.ncols] += string(g.r)
		}
		// A row shorter than the others is padded with \u0000 (no glyph).
		for i := range chars {
			for len([]rune(chars[i])) < j.ncols {
				chars[i] += "\u0000"
			}
		}
		var buf bytes.Buffer
		enc := &pngFast
		if enc.Encode(&buf, img) != nil {
			return nil
		}
		return &sheet{buf.Bytes(), chars}
	}, func(i int, s *sheet) {
		if s == nil {
			return
		}
		name := prefix + strconv.Itoa(len(sheets))
		b.files["assets/"+Namespace+"/textures/"+name+".png"] = s.png
		at.Bytes += len(s.png)
		sheets = append(sheets, sheetDef{Namespace + ":" + name + ".png", jobs[i].drawH, s.chars})
		at.Glyphs += len(jobs[i].part)
	})
	at.Sheets += len(sheets)
	return sheets
}

// writeUIFonts writes the sheets and the fonts delta:ui0 .. delta:ui17.
func (b *builder) writeUIFonts(ab *atlasBuilder, at *DrawAtlas) {
	type provider struct {
		Type     string             `json:"type"`
		File     string             `json:"file,omitempty"`
		Height   int                `json:"height,omitempty"`
		Ascent   *int               `json:"ascent,omitempty"`
		Chars    []string           `json:"chars,omitempty"`
		Advances map[string]float64 `json:"advances,omitempty"`
		ID       string             `json:"id,omitempty"`
	}
	b.writeFaces()
	flat := b.writeSheets(&atlasBuilder{glyphs: ab.flat}, at, "ui/flat")
	sheets := b.writeSheets(ab, at, "ui/sheet")
	adv := map[string]float64{" ": 4}
	for i := 0; i < 10; i++ {
		adv[string(rune(spaceBase+i))] = float64(int(1) << i)
		adv[string(rune(spaceBase+16+i))] = -float64(int(1) << i)
	}
	for dy := 0; dy <= uiMaxDY; dy++ {
		ascent := func(v int) *int { return &v }
		ps := []provider{{Type: "space", Advances: adv}}
		for _, l := range b.letterRows() {
			ps = append(ps, provider{Type: "bitmap", File: l.file, Height: 8, Ascent: ascent(7 - dy), Chars: l.rows})
		}
		// Every picture's piece is drawn from a line's top, on its own line or the one above
		// (resolveLines): two fonts hold the sheets.
		if dy%uiRow == 0 {
			for _, s := range append(slices.Clone(sheets), flat...) {
				ps = append(ps, provider{Type: "bitmap", File: s.file, Height: s.height, Ascent: ascent(7 - dy), Chars: s.chars})
			}
		}
		ps = append(ps, provider{Type: "reference", ID: "minecraft:include/unifont"})
		data, _ := json.Marshal(map[string]any{"providers": ps})
		b.files["assets/"+Namespace+"/font/ui"+strconv.Itoa(dy)+".json"] = data

		small := []provider{{Type: "space", Advances: map[string]float64{" ": float64(smallAdvance(4))}}}
		for _, l := range b.letterRows() {
			small = append(small, provider{Type: "bitmap", File: l.file, Height: 6, Ascent: ascent(6 - dy), Chars: l.rows})
		}
		small = append(small, provider{Type: "reference", ID: "minecraft:include/unifont"})
		data, _ = json.Marshal(map[string]any{"providers": small})
		b.files["assets/"+Namespace+"/font/us"+strconv.Itoa(dy)+".json"] = data

	}
	for dy := uiMinDY(textLarge, 12); dy <= uiMaxDY; dy++ {
		ascent := func(v int) *int { return &v }
		large := []provider{{Type: "space", Advances: map[string]float64{" ": float64(largeAdvance(4))}}}
		for _, l := range b.letterRows() {
			large = append(large, provider{Type: "bitmap", File: l.file, Height: 12, Ascent: ascent(7 - dy), Chars: l.rows})
		}
		large = append(large, provider{Type: "reference", ID: "minecraft:include/unifont"})
		data, _ := json.Marshal(map[string]any{"providers": large})
		b.files["assets/"+Namespace+"/font/ul"+strconv.Itoa(dy)+".json"] = data
	}
}

// bands cuts a picture into glyphs one line tall and at most 128 pixels wide.
func (ab *atlasBuilder) bands(img *image.NRGBA) []bandPiece {
	var out []bandPiece
	b := img.Bounds()
	for y, i := b.Min.Y, 0; y < b.Max.Y; y, i = y+uiRow, i+1 {
		for x := b.Min.X; x < b.Max.X; x += 128 {
			piece := img.SubImage(image.Rect(x, y, min(x+128, b.Max.X), min(y+uiRow, b.Max.Y))).(*image.NRGBA)
			if g, ok := ab.add(piece); ok {
				out = append(out, bandPiece{i, x - b.Min.X, g})
			}
		}
	}
	return out
}

// cutPlace cuts a picture of w*f x h*f pixels, drawn w x h GUI pixels from d pixels below a line's
// top, at the lines.
func (ab *atlasBuilder) cutPlace(big *image.NRGBA, w, h, f, d int) []bandPiece {
	out := []bandPiece{}
	wide := 240 / f
	for i := 0; i*uiRow < h+d; i++ {
		for x := 0; x < w; x += wide {
			cell := image.NewNRGBA(image.Rect(0, 0, (min(x+wide, w)-x)*f, uiRow*f))
			for y := max(0, d-i*uiRow) * f; y < uiRow*f; y++ {
				sy := y + (i*uiRow-d)*f
				if sy >= h*f {
					break
				}
				for xx := range cell.Bounds().Dx() {
					cell.SetNRGBA(xx, y, big.NRGBAAt(big.Bounds().Min.X+x*f+xx, big.Bounds().Min.Y+sy))
				}
			}
			ow := opaqueWidth(cell)
			if ow == 0 {
				continue
			}
			key := "flat" + string(cell.Pix) + fmt.Sprint(cell.Bounds())
			g, ok := ab.byHash[key]
			if !ok {
				k := [2]int{cell.Bounds().Dx(), cell.Bounds().Dy()}
				if ab.flat == nil {
					ab.flat = map[[2]int][]*uiGlyph{}
				}
				u := &uiGlyph{img: cell, r: ab.rune()}
				ab.flat[k] = append(ab.flat[k], u)
				g = glyphRef{u.r, int(0.5+float64(float32(ow)*(float32(uiRow)/float32(uiRow*f)))) + 1}
				ab.byHash[key] = g
			}
			out = append(out, bandPiece{i, x, g})
		}
	}
	return out
}

// resize scales a picture to w x h: averaged down, nearest up (pixel art stays sharp).
func resize(img *image.NRGBA, w, h int) *image.NRGBA {
	sw, sh := img.Bounds().Dx(), img.Bounds().Dy()
	if w <= sw && h <= sh {
		return shrink(img, w, h)
	}
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			// The source pixel under this pixel's middle: an uneven scale stays centred.
			out.SetNRGBA(x, y, img.NRGBAAt((2*x+1)*sw/(2*w), (2*y+1)*sh/(2*h)))
		}
	}
	return out
}

// shrink scales img down to w x h, each pixel the average of the ones it covers (alpha
// weighted).
func shrink(img *image.NRGBA, w, h int) *image.NRGBA {
	sw, sh := img.Bounds().Dx(), img.Bounds().Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		y0, y1 := y*sh/h, max(y*sh/h+1, (y+1)*sh/h)
		for x := 0; x < w; x++ {
			x0, x1 := x*sw/w, max(x*sw/w+1, (x+1)*sw/w)
			var r, g, b, a, n uint32
			for yy := y0; yy < y1; yy++ {
				for xx := x0; xx < x1; xx++ {
					p := img.NRGBAAt(xx, yy)
					r += uint32(p.R) * uint32(p.A)
					g += uint32(p.G) * uint32(p.A)
					b += uint32(p.B) * uint32(p.A)
					a += uint32(p.A)
					n++
				}
			}
			if a == 0 {
				continue
			}
			out.SetNRGBA(x, y, color.NRGBA{uint8(r / a), uint8(g / a), uint8(b / a), uint8(a / n)})
		}
	}
	return out
}

// bandPiece is a glyph of a picture's band, x pixels from its left (the client stitches glyphs
// into 256 pixel font pages: wider ones show as missing).
type bandPiece struct {
	band, x int
	g       glyphRef
}

// textureDir is a texture's folder two deep ("textures/ui", "textures/jsonui_kit").
func textureDir(key string) string {
	parts := strings.SplitN(key, "/", 3)
	if len(parts) < 3 {
		return key
	}
	return parts[0] + "/" + parts[1]
}

var textureRef = regexp.MustCompile(`textures/[A-Za-z0-9_.-]+/`)

// screenPictureDirs are the folders of the packs' own pictures a form's button may name and a
// drawn screen show: textures/ui and every folder the packs' screens name a picture in. A
// pack's other pictures (its mobs', blocks', items' textures) are never a drawn screen's, so no
// glyphs are made of them.
func screenPictureDirs(lib *uiLib) map[string]bool {
	dirs := map[string]bool{"textures/ui": true}
	for full, d := range lib.defs {
		if lib.game[full] {
			continue
		}
		raw, _ := json.Marshal(d)
		for _, m := range textureRef.FindAllString(string(raw), -1) {
			dirs[strings.TrimSuffix(m, "/")] = true
		}
	}
	return dirs
}

// textureDir2 is the folder a texture is in.
func textureDir2(key string) string {
	if i := strings.LastIndexByte(key, '/'); i >= 0 {
		return key[:i+1]
	}
	return ""
}

// factoryNames are the controls the packs name in factories' control_ids and in string
// variables that hold a control's name ("namespace.name"): made by name, not by a tree.
func factoryNames(lib *uiLib) []string {
	var out []string
	seen := map[string]bool{}
	var scan func(v any)
	scan = func(v any) {
		switch t := v.(type) {
		case map[string]any:
			for _, x := range t {
				scan(x)
			}
		case []any:
			for _, x := range t {
				scan(x)
			}
		case string:
			n := strings.TrimPrefix(t, "@")
			if _, ok := lib.defs[n]; ok && !seen[n] && !lib.game[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	for full, d := range lib.defs {
		if !lib.game[full] {
			scan(d)
		}
	}
	return out
}

// absoluteDim: a size that does not depend on the parent's (a number, or "446px").
func absoluteDim(v any) bool {
	switch t := v.(type) {
	case float64:
		return true
	case string:
		n, ok := strings.CutSuffix(strings.TrimSpace(t), "px")
		_, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return ok && err == nil
	}
	return false
}

// bigBoundScales are the scales a bound background is made at up front; a screen at another
// draws the nearest (and asks for its own, PicWants).
var bigBoundScales = []float64{1, 0.8, 0.6}

// bigBoundWants adds the pictures a binding picks outside textures/ and draws bigger than 64
// (a screen's background: 'pokedrock/ui/' + ...) to the wanted pictures, each at the size of the
// control whose shape is its own, so they are there the first time a screen opens.
func bigBoundWants(lib *uiLib, dirs map[string]map[[2]int]bool, wants map[string]map[[2]int]bool) {
	keys := make([]string, 0, len(lib.textures))
	for k := range lib.textures {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for dir, szs := range dirs {
		if strings.HasPrefix(dir, "textures/") || dir == boundButtonDir {
			continue
		}
		var big [][2]int
		for sz := range szs {
			if sz[0] > 0 && max(sz[0], sz[1]) > 64 {
				big = append(big, sz)
			}
		}
		if len(big) == 0 || boundCount(lib, keys, dir) > boundBigMost {
			continue
		}
		for _, key := range keys {
			t := lib.textures[key]
			if t.game || t.isNine || !boundMatch(key, dir) {
				continue
			}
			img := t.decode()
			if img == nil || img.Bounds().Dy() == 0 {
				continue
			}
			aspect := float64(img.Bounds().Dx()) / float64(img.Bounds().Dy())
			best, bestErr := big[0], math.Inf(1)
			for _, sz := range big {
				e := math.Abs(math.Log(aspect * float64(sz[1]) / float64(sz[0])))
				if e < bestErr || e == bestErr && (sz[0] > best[0] || sz[0] == best[0] && sz[1] > best[1]) {
					best, bestErr = sz, e
				}
			}
			if wants[key] == nil {
				wants[key] = map[[2]int]bool{}
			}
			for _, f := range bigBoundScales {
				wants[key][[2]int{scaledDim(best[0], f), scaledDim(best[1], f)}] = true
			}
		}
	}
}
