package bridge

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// gomcjavaWriters are the packets whose bodies (or a version-dependent part of them) go-mcjava
// writes, and the writers a function that sends one must call. Delta does not hand-write these:
// their layouts differ between the client versions, and go-mcjava is where that is handled.
var gomcjavaWriters = map[string][]string{
	"ClientboundPlayLogin":               {"play.WriteSpawnInfo", "p.writeSpawnInfo"},
	"ClientboundPlayRespawn":             {"play.WriteSpawnInfo", "p.writeSpawnInfo"},
	"ClientboundPlayEntityPositionSync":  {"play.EntityPositionSync", "play.SteppedPath"},
	"ClientboundPlayMoveEntityPos":       {"play.MoveEntityPos"},
	"ClientboundPlayMoveEntityPosRot":    {"play.MoveEntityPosRot"},
	"ClientboundPlayMoveEntityRot":       {"play.MoveEntityRot"},
	"ClientboundPlayLevelParticles":      {"play.LevelParticles"},
	"ClientboundPlayOpenSignEditor":      {"play.OpenSignEditor"},
	"ClientboundPlayAnimate":             {"play.Animate", "play.Swing"},
	"ClientboundPlaySwingAnimation":      {"play.Swing"},
	"ClientboundPlayTransfer":            {"play.Transfer"},
	"ClientboundConfigurationTransfer":   {"play.Transfer"},
	"ClientboundPlayExplode":             {"play.Explode"},
	"ClientboundPlayAddEntityMotion":     {"play.AddEntityMotion"},
	"ClientboundPlayRecipeBookAdd":       {"jrecipe.WriteBookAdd"},
	"ClientboundPlayPlaceGhostRecipe":    {"jrecipe.WritePlaceGhost"},
	"ClientboundPlayLevelChunkWithLight": {"Encode", "EncodeSection"},
	"ClientboundPlayCommands":            {"encode"},
}

// TestNoHandWrittenGomcjavaPackets fails when a function sends one of gomcjavaWriters' packets
// without calling its go-mcjava writer: the body was written by hand.
func TestNoHandWrittenGomcjavaPackets(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			body := string(src[fset.Position(fn.Body.Pos()).Offset:fset.Position(fn.Body.End()).Offset])
			for pk, writers := range gomcjavaWriters {
				if !strings.Contains(body, "latest."+pk+",") && !strings.Contains(body, "latest."+pk+")") {
					continue
				}
				found := false
				for _, wr := range writers {
					if strings.Contains(body, wr+"(") {
						found = true
					}
				}
				if !found {
					t.Errorf("%s: %s sends %s without %v: write it with go-mcjava", fset.Position(fn.Pos()), fn.Name.Name, pk, writers)
				}
			}
		}
	}
}
