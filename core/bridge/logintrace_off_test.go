package bridge

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A debug_login file turns the trace on only while fresh; a forgotten one stops counting.
func TestDebugLoginFileExpires(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	if debugLoginFresh(dir, now) || debugLoginFresh("", now) {
		t.Fatal("trace on with no debug_login file")
	}
	f := filepath.Join(dir, "debug_login")
	if err := os.WriteFile(f, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !debugLoginFresh(dir, now) {
		t.Fatal("fresh debug_login file did not turn the trace on")
	}
	old := now.Add(-18 * time.Hour)
	if err := os.Chtimes(f, old, old); err != nil {
		t.Fatal(err)
	}
	if debugLoginFresh(dir, now) {
		t.Fatal("an 18-hour-old debug_login file still turns the trace on")
	}
}

func TestDebugPacketsOffWords(t *testing.T) {
	saved := cfg
	defer func() { cfg = saved }()
	for v, want := range map[string]bool{"": false, "0": false, "false": false, "off": false, "1": true, "on": true, "true": true} {
		cfg.Options = map[string]string{"debug_packets": v}
		if got := optionOn("debug_packets"); got != want {
			t.Errorf("debug_packets=%q: on=%v, want %v", v, got, want)
		}
	}
}
