package bridge

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ezchr/go-mcjava/latest"
	"github.com/ezchr/go-mcjava/version"
)

// newestIDOK are the registries whose newest (latest.*) ids the bridge may use directly, and why.
// Every other registry is numbered differently by older clients and must be looked up per client
// (p.ver().BuiltinID or .Builtin).
var newestIDOK = map[string]string{
	"minecraft:item":           "held in jitem stacks and particle options, which map them per client",
	"minecraft:particle_type":  "existence checks only; written through play.WriteParticle",
	"minecraft:sound_event":    "existence checks only; written with p.ver()",
	"minecraft:attribute":      "same in all versions; mapped through BuiltinTable for older ones too",
	"minecraft:slot_display":   "same in all versions",
	"minecraft:enchantment":    "same in all versions",
	"minecraft:trim_material":  "same in all versions",
	"minecraft:trim_pattern":   "same in all versions",
	"minecraft:banner_pattern": "same in all versions",
}

// sameEverywhere are the newestIDOK registries that are allowed because their numbering is the
// same for every client version: checked below.
var sameEverywhere = []string{"minecraft:attribute", "minecraft:slot_display"}
var sameSynced = []string{"minecraft:enchantment", "minecraft:trim_material", "minecraft:trim_pattern", "minecraft:banner_pattern"}

var newestIDUse = regexp.MustCompile(`latest\.(?:BuiltinID|RegistryID)\("([a-z_:/]+)"|latest\.Builtin\["([a-z_:/]+)"\]`)

// TestNewestRegistryIDs fails when the bridge writes a newest-version registry id of a registry
// older clients number differently.
func TestNewestRegistryIDs(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range newestIDUse.FindAllStringSubmatch(string(src), -1) {
			reg := m[1] + m[2]
			if _, ok := newestIDOK[reg]; !ok {
				t.Errorf("%s: newest %s id: look it up for the client version (p.ver().BuiltinID)", name, reg)
			}
		}
	}
	for _, v := range version.All {
		for _, reg := range sameEverywhere {
			for name, id := range latest.Builtin[reg] {
				if v.BuiltinID(reg, name) != id {
					t.Errorf("%s: %s %s is %d, newest %d", v.Name, reg, name, v.BuiltinID(reg, name), id)
				}
			}
		}
		for _, reg := range sameSynced {
			for i, name := range latest.Registries[reg] {
				id := int32(i)
				if v.RegistryID(reg, name) != id {
					t.Errorf("%s: %s %s is %d, newest %d", v.Name, reg, name, v.RegistryID(reg, name), id)
				}
			}
		}
	}
}
