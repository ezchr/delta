package javamap

import (
	"testing"

	"github.com/ezchr/go-mcjava/latest"
	"github.com/ezchr/go-mcjava/version"
)

// TestTablesMatchGoMcjava fails when go-mcjava's newest version moves past the one these tables
// are numbered for: go-mcjava reads every id the bridge writes as its newest version's, so the
// tables (and internal/blocks/javastates_gen.go) must be renumbered for it in the same change.
func TestTablesMatchGoMcjava(t *testing.T) {
	if n := version.Newest.BlockStates; n != JavaStateCount {
		t.Fatalf("go-mcjava's newest version (%s, %s) has %d block states, the tables %d: renumber them for it",
			version.Newest.Name, latest.Package, n, JavaStateCount)
	}
	if n := len(latest.Builtin["minecraft:item"]); n != JavaItemCount {
		t.Fatalf("go-mcjava's newest version (%s) has %d items, the tables %d: renumber them for it",
			version.Newest.Name, n, JavaItemCount)
	}
}
