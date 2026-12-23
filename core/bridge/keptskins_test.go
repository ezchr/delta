package bridge

import (
	"os"
	"testing"

	jserver "github.com/ezchr/go-mcjava/server"
	"github.com/ezchr/go-mcjava/version"
)

// TestKeptSkin: a signed skin is kept by XUID; an unsigned one or a strange XUID is not.
func TestKeptSkin(t *testing.T) {
	old := cfg.DataDir
	cfg.DataDir = t.TempDir()
	defer func() { cfg.DataDir = old }()
	p, _ := soundPlayer(t, version.Newest)
	p.profile.Properties = []jserver.Property{{Name: "textures", Value: "v"}}
	p.keepSkin("12")
	if _, err := os.Stat(keptSkinFile("12")); err == nil {
		t.Fatal("an unsigned skin was kept")
	}
	p.profile.Properties[0].Signature = "s"
	p.keepSkin("12")
	if b, _ := os.ReadFile(keptSkinFile("12")); string(b) != `{"value":"v","signature":"s"}` {
		t.Fatalf("kept %q", b)
	}
	if keptSkinFile("../1") != "" {
		t.Fatal("a path was taken as XUID")
	}
}
