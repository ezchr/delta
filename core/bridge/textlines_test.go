package bridge

import (
	"slices"
	"testing"

	jitem "github.com/ezchr/go-mcjava/item"
)

// TestItemNameLines: a name with a literal "\n" (a pack's lang entry) is one Java name line, and
// the rest is lore, each line keeping the § codes in effect.
func TestItemNameLines(t *testing.T) {
	name, lore := itemNameLines(`§6Heillish Chestplate\n§c+2 ♥, §l+ II\n+ II`)
	if name.Text != "§6Heillish Chestplate" {
		t.Errorf("name %q", name.Text)
	}
	var got []string
	for _, l := range lore {
		got = append(got, l.Text)
	}
	if want := []string{"§6§c+2 ♥, §l+ II", "§c§l+ II"}; !slices.Equal(got, want) {
		t.Errorf("lore %q, want %q", got, want)
	}
	if n, l := itemNameLines("Plain"); n.Text != "Plain" || l != nil {
		t.Errorf("one line: %q %v", n.Text, l)
	}
	if got := bedrockLines("§aa§rb\nc"); !slices.Equal(got, []string{"§aa§rb", "c"}) {
		t.Errorf("reset: %q", got)
	}
	if got := oneLine(`§eBoss\n§cPhase 2`); got != "§eBoss §cPhase 2" {
		t.Errorf("oneLine %q", got)
	}
}

// TestPackItemNameLore: the pack name's other lines go above the item's own lore; a custom name
// replaces them.
func TestPackItemNameLore(t *testing.T) {
	js := &jitem.Stack{}
	js.Lore = []jitem.Text{{Text: "own"}}
	n, extra := itemNameLines(`A\nB`)
	js.ItemName = n
	js.Lore = append(extra, js.Lore...)
	if len(js.Lore) != 2 || js.Lore[0].Text != "B" || js.Lore[1].Text != "own" {
		t.Errorf("lore %+v", js.Lore)
	}
}
