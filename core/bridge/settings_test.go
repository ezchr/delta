package bridge

import (
	"os"
	"strings"
	"testing"

	"github.com/ezchr/go-mcjava/latest"
	"github.com/ezchr/go-mcjava/version"
)

func TestSettings(t *testing.T) {
	old := cfg.DataDir
	cfg.DataDir = t.TempDir()
	defer func() { cfg.DataDir = old }()
	p, take := soundPlayer(t, version.Newest)
	p.rem = nil
	if !p.settings().menuSmall() {
		t.Fatal("small is not the default")
	}
	p.showSettings()
	out := take()
	if len(out) != 1 || out[0].id != latest.ClientboundPlayShowDialog {
		t.Fatalf("%d packets", len(out))
	}
	for _, want := range []string{"JSON UI menu size", "Original size", "> Small size <", settingsAction + "menu_size/original"} {
		if !strings.Contains(string(out[0].w.B), want) {
			t.Errorf("dialog lacks %q", want)
		}
	}
	p.setSetting("menu_size", "original")
	if out := take(); len(out) != 1 || !strings.Contains(string(out[0].w.B), "> Original size <") {
		t.Fatal("not shown again with the choice")
	}
	if _, err := os.Stat(p.settingsFile()); err != nil {
		t.Fatal("not saved:", err)
	}
	p.sets = nil // a rejoin
	if p.settings().menuSmall() {
		t.Fatal("choice lost on rejoin")
	}
}
