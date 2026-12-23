// Package share keeps one copy of the NBT values servers repeat: every connection to a server gets the
// same megabytes of block and item definitions, which decode to tens of MB of maps each time. What it
// returns is shared by all players and must not be changed.
package share

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"sync"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// maxKept is how many values are kept before they are forgotten (and shared anew from then on).
const maxKept = 1 << 19

// Key identifies a value: equal values have equal keys.
type Key [16]byte

var (
	mu   sync.Mutex
	kept = map[Key]any{}
)

// Blocks replaces the values in the list by their shared copies and returns the list's key.
func Blocks(l []protocol.BlockEntry) Key {
	mu.Lock()
	defer mu.Unlock()
	var buf []byte
	for i := range l {
		l[i].Name = str(l[i].Name)
		m, k := value(l[i].Properties)
		l[i].Properties = m.(map[string]any)
		buf = append(append(append(buf, l[i].Name...), 0), k[:]...)
	}
	return key(buf)
}

// Items replaces the values in the list by their shared copies.
func Items(l []protocol.ItemEntry) {
	mu.Lock()
	defer mu.Unlock()
	for i := range l {
		l[i].Name = str(l[i].Name)
		m, _ := value(l[i].Data)
		l[i].Data = m.(map[string]any)
	}
}

// State returns the shared copies of a block state's name and properties.
func State(name string, props map[string]any) (string, map[string]any) {
	mu.Lock()
	defer mu.Unlock()
	m, _ := value(props)
	return str(name), m.(map[string]any)
}

func str(s string) string {
	v, _ := value(s)
	return v.(string)
}

// value returns the one copy of v and its key. The parts of v are shared first, so two values are equal
// exactly when the keys of their parts are.
func value(v any) (any, Key) {
	var buf []byte
	switch t := v.(type) {
	case map[string]any:
		if t == nil {
			return t, Key{}
		}
		names := make([]string, 0, len(t))
		for k := range t {
			names = append(names, k)
		}
		slices.Sort(names)
		out := make(map[string]any, len(t))
		buf = append(make([]byte, 0, 1+len(t)*32), 'm')
		for _, n := range names {
			y, h := value(t[n])
			name, nk := value(n)
			out[name.(string)] = y
			buf = append(append(buf, nk[:]...), h[:]...)
		}
		v = out
	case []any:
		out := make([]any, len(t))
		buf = append(make([]byte, 0, 1+len(t)*16), 'l')
		for i, x := range t {
			y, h := value(x)
			out[i] = y
			buf = append(buf, h[:]...)
		}
		v = out
	case string:
		buf = append(append(make([]byte, 0, 1+len(t)), 's'), t...)
	// Numbers: nothing to share, the type is part of the key.
	case uint8:
		return v, Key{1, t}
	case int16:
		return v, number(2, uint64(uint16(t)))
	case int32:
		return v, number(3, uint64(uint32(t)))
	case int64:
		return v, number(4, uint64(t))
	case float32:
		return v, number(5, uint64(math.Float32bits(t)))
	case float64:
		return v, number(6, math.Float64bits(t))
	default: // byte, int and long arrays
		return v, key(fmt.Appendf([]byte{'x'}, "%T%v", v, v))
	}
	k := key(buf)
	if old, ok := kept[k]; ok {
		return old, k
	}
	if len(kept) >= maxKept {
		clear(kept)
	}
	kept[k] = v
	return v, k
}

func number(kind byte, n uint64) Key {
	k := Key{kind}
	binary.LittleEndian.PutUint64(k[8:], n)
	return k
}

func key(b []byte) (k Key) {
	sum := sha256.Sum256(b)
	copy(k[:], sum[:])
	return k
}
