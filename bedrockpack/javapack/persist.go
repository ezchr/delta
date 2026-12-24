package javapack

import (
	"bytes"
	"encoding/gob"
	"errors"
	"image/color"
	"sort"
	"sync"

	"github.com/ezchr/delta/bedrockpack/anim"
)

// A conversion's result kept on disk next to its Java pack, so a restart serves the pack without
// converting again (EncodeResult, DecodeResult). The Java pack itself (Zip) is not in it. The
// drawn screens' atlas keeps its tables; the packs' UI it lays screens out with is read again from
// the packs when a screen is first drawn.

// savedResult is a Result as it is kept.
type savedResult struct {
	Res  Result // Zip, Draw and Side left out
	Draw *savedAtlas
	Side *savedSide
}

type savedGlyph struct {
	R   rune
	Adv int
}

type savedNine struct {
	SW, SH, L, T, R, B int
	Caps               map[string][2]savedGlyph
	Mid                []color.NRGBA
	Varied             bool
}

type savedBand struct {
	Band, X int
	G       savedGlyph
}

type savedBarKey struct {
	Off, N, LogW int
	Alpha        uint8
}

type savedAtlas struct {
	Variants              [][2]int
	Have                  map[int][][2]int
	GameVariants          map[[2]int]int
	Bound                 map[string]boundRef
	Fine                  bool
	BoundGroups           []boundGroup
	FormIcons             map[string]rune
	FormIconAdv           map[string]uint8
	Nine                  map[string]savedNine
	PlainSize             map[string][2]int
	Soft                  map[string][][2]int
	Sharp                 map[string]map[[3]int][]savedBand
	Plain                 map[string]map[[2]int][]savedBand
	Bars                  map[savedBarKey]savedGlyph
	Alphas                []uint8
	Icons                 bool
	Sheets, Glyphs, Bytes int
}

type savedSide struct {
	At    *savedAtlas
	MaxDY int
	// TextDY, First, Span: SideAtlas's.
	TextDY      int
	First, Span rune
	Game  bool
}

func sg(g glyphRef) savedGlyph { return savedGlyph{g.r, g.advance} }
func lg(g savedGlyph) glyphRef { return glyphRef{g.R, g.Adv} }

func saveAtlas(a *DrawAtlas) *savedAtlas {
	if a == nil {
		return nil
	}
	s := &savedAtlas{FormIcons: a.formIcons, FormIconAdv: a.formIconAdv, Nine: map[string]savedNine{},
		PlainSize: map[string][2]int{}, Plain: map[string]map[[2]int][]savedBand{}, Bars: map[savedBarKey]savedGlyph{},
		Alphas: a.alphas, Icons: a.icons, Sheets: a.Sheets, Glyphs: a.Glyphs, Bytes: a.Bytes}
	for _, v := range a.variants {
		s.Variants = append(s.Variants, [2]int{v.size, v.lift})
	}
	s.Bound, s.BoundGroups, s.Fine = a.bound, a.boundGroups, a.fine
	for v, n := range a.gameVariants {
		if s.GameVariants == nil {
			s.GameVariants = map[[2]int]int{}
		}
		s.GameVariants[[2]int{v.size, v.lift}] = n
	}
	if a.have != nil {
		s.Have = map[int][][2]int{}
		for i, vs := range a.have {
			for v := range vs {
				s.Have[i] = append(s.Have[i], [2]int{v.size, v.lift})
			}
			sort.Slice(s.Have[i], func(x, y int) bool {
				return s.Have[i][x][0] < s.Have[i][y][0] || s.Have[i][x][0] == s.Have[i][y][0] && s.Have[i][x][1] < s.Have[i][y][1]
			})
		}
	}
	for k, n := range a.nine {
		sn := savedNine{SW: n.sw, SH: n.sh, L: n.l, T: n.t, R: n.r, B: n.b, Caps: map[string][2]savedGlyph{}, Mid: n.mid, Varied: n.varied}
		for ck, c := range n.caps {
			sn.Caps[ck] = [2]savedGlyph{sg(c[0]), sg(c[1])}
		}
		s.Nine[k] = sn
	}
	for k, p := range a.plain {
		s.PlainSize[k] = [2]int{p.sw, p.sh}
		for sz := range p.soft {
			if s.Soft == nil {
				s.Soft = map[string][][2]int{}
			}
			s.Soft[k] = append(s.Soft[k], sz)
		}
		for at, bs := range p.sharp {
			if s.Sharp == nil {
				s.Sharp = map[string]map[[3]int][]savedBand{}
			}
			if s.Sharp[k] == nil {
				s.Sharp[k] = map[[3]int][]savedBand{}
			}
			out := make([]savedBand, len(bs))
			for i, b := range bs {
				out[i] = savedBand{b.band, b.x, sg(b.g)}
			}
			s.Sharp[k][at] = out
		}
		m := map[[2]int][]savedBand{}
		for sz, bs := range p.sizes {
			out := make([]savedBand, len(bs))
			for i, b := range bs {
				out[i] = savedBand{b.band, b.x, sg(b.g)}
			}
			m[sz] = out
		}
		s.Plain[k] = m
	}
	for k, g := range a.bars {
		s.Bars[savedBarKey{k.off, k.n, k.logw, k.alpha}] = sg(g)
	}
	return s
}

func loadAtlas(s *savedAtlas, libFn func() *uiLib) *DrawAtlas {
	if s == nil {
		return nil
	}
	a := &DrawAtlas{libOnce: &sync.Once{}, libFn: libFn, formIcons: s.FormIcons, formIconAdv: s.FormIconAdv,
		nine: map[string]*nineInfo{}, plain: map[string]*plainInfo{}, bars: map[barKey]glyphRef{},
		alphas: s.Alphas, icons: s.Icons, Sheets: s.Sheets, Glyphs: s.Glyphs, Bytes: s.Bytes}
	for _, v := range s.Variants {
		a.variants = append(a.variants, iconVariant{v[0], v[1]})
	}
	a.bound, a.boundGroups, a.fine = s.Bound, s.BoundGroups, s.Fine
	for v, n := range s.GameVariants {
		if a.gameVariants == nil {
			a.gameVariants = map[iconVariant]int{}
		}
		a.gameVariants[iconVariant{v[0], v[1]}] = n
	}
	if s.Have != nil {
		a.have = map[int]map[iconVariant]bool{}
		for i, vs := range s.Have {
			a.have[i] = map[iconVariant]bool{}
			for _, v := range vs {
				a.have[i][iconVariant{v[0], v[1]}] = true
			}
		}
	}
	for k, n := range s.Nine {
		ni := &nineInfo{sw: n.SW, sh: n.SH, l: n.L, t: n.T, r: n.R, b: n.B, caps: map[string][2]glyphRef{}, mid: n.Mid, varied: n.Varied}
		for ck, c := range n.Caps {
			ni.caps[ck] = [2]glyphRef{lg(c[0]), lg(c[1])}
		}
		a.nine[k] = ni
	}
	for k, m := range s.Plain {
		pi := &plainInfo{sw: s.PlainSize[k][0], sh: s.PlainSize[k][1], sizes: map[[2]int][]bandPiece{}}
		for sz, bs := range m {
			out := make([]bandPiece, len(bs))
			for i, b := range bs {
				out[i] = bandPiece{b.Band, b.X, lg(b.G)}
			}
			pi.sizes[sz] = out
		}
		for at, bs := range s.Sharp[k] {
			if pi.sharp == nil {
				pi.sharp = map[[3]int][]bandPiece{}
			}
			out := make([]bandPiece, len(bs))
			for i, b := range bs {
				out[i] = bandPiece{b.Band, b.X, lg(b.G)}
			}
			pi.sharp[at] = out
		}
		for _, sz := range s.Soft[k] {
			pi.soften(sz)
		}
		a.plain[k] = pi
	}
	for k, g := range s.Bars {
		a.bars[barKey{k.Off, k.N, k.LogW, k.Alpha}] = lg(g)
	}
	return a
}

// EncodeResult is the result as it is kept on disk (without its Zip).
func EncodeResult(r *Result) ([]byte, error) {
	s := savedResult{Res: *r, Draw: saveAtlas(r.Draw)}
	s.Res.Zip, s.Res.Draw, s.Res.Side = nil, nil, nil
	if r.Side != nil {
		s.Side = &savedSide{At: saveAtlas(r.Side.at), MaxDY: r.Side.maxDY, TextDY: r.Side.textDY, First: r.Side.first, Span: r.Side.span, Game: r.Side.game != nil || r.Side.gameOnce != nil}
	}
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(&s); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// DecodeResult reads a kept result back. sources gives the packs it was converted from and the
// game's UI (Input.Packs, Input.GameUI), read when a drawn screen or the sidebar first needs them.
func DecodeResult(b []byte, sources func() (packs []*Source, gameUI *Source)) (*Result, error) {
	var s savedResult
	if err := gob.NewDecoder(bytes.NewReader(b)).Decode(&s); err != nil {
		return nil, err
	}
	r := s.Res
	sources = sync.OnceValues(sources)
	r.hud = lazyHudView(sources)
	if r.HudOverlay != nil {
		r.HudOverlay.eng, r.HudOverlay.wants = r.hud, &hudWants{}
	}
	var once sync.Once
	var lib *uiLib
	libFn := func() *uiLib {
		once.Do(func() {
			packs, game := sources()
			lib = loadUILibOn(game, packs)
		})
		return lib
	}
	r.Draw = loadAtlas(s.Draw, libFn)
	var animOnce sync.Once
	var animLib *anim.Library
	animFn := func() *anim.Library {
		animOnce.Do(func() {
			packs, _ := sources()
			animLib = animLibrary(packs)
		})
		return animLib
	}
	for _, e := range r.Entities {
		if e.Anim != nil {
			e.Anim.SetLibrary(animFn)
		}
	}
	if s.Side != nil {
		sa := &SideAtlas{at: loadAtlas(s.Side.At, libFn), maxDY: s.Side.MaxDY, textDY: s.Side.TextDY, first: s.Side.First, span: s.Side.Span}
		if s.Side.Game {
			sa.gameOnce = &sync.Once{}
			sa.gameFn = func() *uiLib { _, game := sources(); return gameSideLib(game) }
		}
		r.Side = sa
	}
	return &r, nil
}

// The atlases are kept as savedAtlas; inside a Result they are always nil when encoded. These
// make the types encodable at all (gob refuses a type with no exported fields).
func (a *DrawAtlas) GobEncode() ([]byte, error) { return nil, errNotKept }
func (a *DrawAtlas) GobDecode([]byte) error     { return errNotKept }
func (a *SideAtlas) GobEncode() ([]byte, error) { return nil, errNotKept }
func (a *SideAtlas) GobDecode([]byte) error     { return errNotKept }

var errNotKept = errors.New("javapack: atlases are kept on their own")
