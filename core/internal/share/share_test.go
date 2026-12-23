package share

import (
	"reflect"
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

func list() []protocol.BlockEntry {
	return []protocol.BlockEntry{
		{Name: "a:b", Properties: map[string]any{"n": int32(1), "l": []any{"x", map[string]any{"b": uint8(1)}}, "arr": [2]byte{1, 2}}},
		{Name: "a:c", Properties: map[string]any{"n": int64(1), "empty": map[string]any{}}},
		{Name: "a:d"},
	}
}

func TestBlocksKeepValuesAndShareThem(t *testing.T) {
	a, b, want := list(), list(), list()
	ka, kb := Blocks(a), Blocks(b)
	if !reflect.DeepEqual(a, want) || !reflect.DeepEqual(b, want) {
		t.Fatalf("values changed: %v", a)
	}
	if ka != kb {
		t.Fatal("equal lists have different keys")
	}
	if reflect.ValueOf(a[0].Properties).Pointer() != reflect.ValueOf(b[0].Properties).Pointer() {
		t.Fatal("equal properties are not shared")
	}
	c := list()
	c[0].Properties["n"] = int64(1) // another type is another value
	if Blocks(c) == ka {
		t.Fatal("different lists have the same key")
	}
}
