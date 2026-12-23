package bridge

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/ezchr/go-mcjava/version"
)

// TestEntityDataFieldsExist: every entity data field the bridge writes is in the tables of every
// client version (a field a version lacks is not written to it, but none of these should lack).
func TestEntityDataFieldsExist(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "entitydata.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	ast.Inspect(f, func(x ast.Node) bool {
		lit, ok := x.(*ast.CompositeLit)
		if !ok || len(lit.Elts) != 2 {
			return true
		}
		a, ok1 := lit.Elts[0].(*ast.BasicLit)
		b, ok2 := lit.Elts[1].(*ast.BasicLit)
		if !ok1 || !ok2 || a.Kind != token.STRING || b.Kind != token.STRING {
			return true
		}
		class, _ := strconv.Unquote(a.Value)
		field, _ := strconv.Unquote(b.Value)
		n++
		for _, v := range version.All {
			if _, _, ok := v.EntityDataField(class, field); !ok && !(class == "Cushion" && v.Name == "26.2") { // cushions came in 26.3
				t.Errorf("%s has no entity data field %s.%s", v.Name, class, field)
			}
		}
		return true
	})
	if n < 100 {
		t.Fatalf("only %d fields found in entitydata.go", n)
	}
}

// rawEntityData matches an entity data entry written by hand: an index byte followed by a
// serializer id, as numbers or named constants instead of a dataHead/dataWriter lookup.
var rawEntityData = regexp.MustCompile(`\.Byte\([^)]*\)\s*\n\s*\w+\.VarInt\((ser[A-Z]\w*|\d+)\)`)

// TestNoRawEntityDataIndexes fails when the bridge writes an entity data index or serializer as a
// number or a constant of its own: they move between versions (look them up with dataHead or a
// dataWriter and an edField).
func TestNoRawEntityDataIndexes(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		s := string(src)
		// Only in functions that send entity data: other packets have bytes and VarInts too.
		f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			body := s[fn.Body.Pos()-f.FileStart : fn.Body.End()-f.FileStart]
			if !strings.Contains(body, "ClientboundPlaySetEntityData") && !strings.Contains(body, "dataWriter") {
				continue
			}
			for _, m := range rawEntityData.FindAllString(body, -1) {
				t.Errorf("%s: %s: entity data written by hand: %q", name, fn.Name.Name, m)
			}
		}
		if regexp.MustCompile(`(?m)^\s*ser[A-Z]\w*\s*=\s*\d+`).MatchString(s) {
			t.Errorf("%s: a serializer id constant: use the version tables", name)
		}
		if regexp.MustCompile(`latest\.(Data[A-Z]\w*|Serializer[A-Z]\w*)`).MatchString(s) {
			t.Errorf("%s: an entity data index or serializer of the newest version: use an edField", name)
		}
	}
}
