package javapack

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestDrawCorpus lays out the form screens of every pack under DELTA_UI_CORPUS (any folder
// with a ui/ folder of .json files) for each text its bindings test a form's title or text
// for, and reports per pack which screens draw and what keeps the rest plain.
func TestDrawCorpus(t *testing.T) {
	root := os.Getenv("DELTA_UI_CORPUS")
	if root == "" {
		t.Skip("DELTA_UI_CORPUS not set")
	}
	var game *Source
	if g := os.Getenv("DELTA_UI_GAME"); g != "" {
		game, _ = ReadDir(g)
	}
	var packs []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if n := d.Name(); n == ".git" || n == "node_modules" || n == "official" || n == "schemas" {
			return filepath.SkipDir
		}
		if d.Name() == "ui" {
			if m, _ := filepath.Glob(filepath.Join(p, "*.json")); len(m) > 0 {
				packs = append(packs, filepath.Dir(p))
			}
		}
		return nil
	})
	lit := regexp.MustCompile(`'([^']*)'`)
	for _, pd := range packs {
		src, err := ReadDir(pd)
		if err != nil {
			continue
		}
		lib := loadUILibOn(game, []*Source{src})
		rel, _ := filepath.Rel(root, pd)
		if lib.root == "" {
			t.Logf("%s: no form screen of its own", rel)
			continue
		}
		// The texts the pack's bindings look for in #title_text or #form_text.
		tries := map[string]bool{"": true}
		for full, d := range lib.defs {
			if lib.game[full] {
				continue
			}
			raw, _ := json.Marshal(d)
			for _, m := range lit.FindAllStringSubmatch(string(raw), -1) {
				if m[1] != "" && len(tries) < 100000 {
					tries[m[1]] = true
				}
			}
		}
		keys := make([]string, 0, len(tries))
		for k := range tries {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		drawn, plain := []string{}, map[string]int{}
		for _, k := range keys {
			for _, asBody := range []bool{false, true} {
				d := &DrawData{Title: k, Toggles: map[string]bool{}, Scroll: map[string]int{},
					Buttons: []FormButtonIn{{Text: "One"}, {Text: "Two"}, {Text: "Three"}}}
				if asBody {
					d.Title, d.Body = "Menu", k
				}
				dl, ok := lib.LayoutForm(d)
				if ok {
					drawn = append(drawn, quoteTry(k, asBody, dl))
					break
				}
				why := "nothing drawn"
				if dl != nil && len(dl.Missing) > 0 {
					why = strings.Join(dl.Missing, ", ")
				}
				plain[why]++
			}
		}
		t.Logf("%s: root %s; drawn %d of %d texts %v", rel, lib.root, len(drawn), len(keys), drawn)
		for why, n := range plain {
			t.Logf("    plain x%d: %s", n, why)
		}
	}
}

func quoteTry(k string, body bool, dl *DrawList) string {
	where := "title"
	if body {
		where = "text"
	}
	if len(k) > 24 {
		k = k[:24]
	}
	return where + " " + strings.ToValidUTF8(k, "?") + " " + itoa(dl.W) + "x" + itoa(dl.H)
}
