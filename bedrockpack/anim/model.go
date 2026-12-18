package anim

import (
	"bytes"
	"encoding/gob"
	"sync"
)

// MaxParts is the most displays one mob is drawn with. A model with more moving bones than this
// has the ones that move least merged into their parents.
const MaxParts = 24

// Part is one display of an animated model.
type Part struct {
	Bone  int     // the bone it moves with; -1: the model's root (it never moves)
	Model string  // item_model id; the part's pivot is at the model's (8, 8, 8)
	Index int     // the item's custom model data (first float): which of the item's models
	K     float64 // how much the model was shrunk to fit Java's model box (<= 1)
}

// Model is an entity type's animated model: its displays, and its rig, compiled when first
// asked for.
type Model struct {
	Parts []Part
	// Full is the model in full detail, a part for every bone that moves, when Parts is a
	// merged set and the conversion was asked for both (nil otherwise). Shown for the mobs
	// nearest to the player.
	Full []Part

	src  *Source
	lib  *Library
	once sync.Once
	rig  *Rig

	// libOnce and libFn make lib when first needed, for a model read back from disk.
	libOnce *sync.Once
	libFn   func() *Library
}

// library is the model's animation files.
func (m *Model) library() *Library {
	if m.libOnce != nil {
		m.libOnce.Do(func() { m.lib = m.libFn() })
	}
	return m.lib
}

// SetLibrary gives a model read back from disk its animation files, made when first needed.
func (m *Model) SetLibrary(fn func() *Library) { m.libOnce, m.libFn = &sync.Once{}, fn }

type savedModel struct {
	Parts, Full []Part
	Src         *Source
}

// GobEncode keeps the model's parts and entity scripts; its animation files are not kept with it
// (SetLibrary).
func (m *Model) GobEncode() ([]byte, error) {
	var b bytes.Buffer
	err := gob.NewEncoder(&b).Encode(savedModel{m.Parts, m.Full, m.src})
	return b.Bytes(), err
}

func (m *Model) GobDecode(b []byte) error {
	var s savedModel
	if err := gob.NewDecoder(bytes.NewReader(b)).Decode(&s); err != nil {
		return err
	}
	m.Parts, m.Full, m.src = s.Parts, s.Full, s.Src
	return nil
}

// NewModel returns a model whose rig is compiled from src and lib on first use.
func NewModel(parts []Part, src *Source, lib *Library) *Model {
	return &Model{Parts: parts, src: src, lib: lib}
}

// Rig is the model's rig, compiled for the bones its parts move with.
func (m *Model) Rig() *Rig {
	m.once.Do(func() {
		need := make([]int, 0, len(m.Parts)+len(m.Full))
		for _, p := range append(append([]Part(nil), m.Parts...), m.Full...) {
			if p.Bone >= 0 {
				need = append(need, p.Bone)
			}
		}
		if len(need) == 0 && len(m.src.Effects) == 0 {
			// Nothing moves: compile the scripts only (scripts.scale needs them).
			src := *m.src
			src.Animate = nil
			m.rig = Compile(&src, m.library(), []int{})
			return
		}
		m.rig = Compile(m.src, m.library(), need)
	})
	return m.rig
}

// Moves reports whether the model has a part that an animation moves.
func (m *Model) Moves() bool {
	if m == nil {
		return false
	}
	for _, p := range m.Parts {
		if p.Bone >= 0 {
			return true
		}
	}
	return false
}

// Emits reports whether the model's animations may start particle effects.
func (m *Model) Emits() bool { return m != nil && len(m.src.Effects) > 0 }

// FullRig compiles the model's rig for every bone (for tools and tests; not kept).
func (m *Model) FullRig() *Rig { return Compile(m.src, m.library(), nil) }

// Play plays an animation on top of a state of this model's rig (State.Play); one the entity
// file does not list is compiled from the kept animation files.
func (m *Model) Play(s *State, id string, blendOut float64, stop string) bool {
	return s.Play(id, blendOut, stop, m.library())
}
