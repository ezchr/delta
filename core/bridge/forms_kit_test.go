package bridge

import (
	"encoding/json"
	"testing"
)

func TestStripKitMarkers(t *testing.T) {
	bf := &bedrockForm{Title: "§j§l:s2_menu;1§j§u:s2_menu;Season 2", Content: json.RawMessage(`"[p0]§6$750"`),
		Buttons: []formElement{{Text: "[P][N]Upgrades"}, {Text: "[p20]§eNext: Stone Pick\n§7line two"}, {Text: "§a[S]Pickaxe"}, {Text: "Team"}}}
	stripKitMarkers(bf)
	var c string
	_ = json.Unmarshal(bf.Content, &c)
	want := []string{"Upgrades", "§eNext: Stone Pick\n§7line two", "§aPickaxe", "Team"}
	if bf.Title != "Season 2" || c != "§6$750" {
		t.Fatalf("title %q content %q", bf.Title, c)
	}
	for i, w := range want {
		if string(bf.Buttons[i].Text) != w {
			t.Errorf("button %d %q, want %q", i, bf.Buttons[i].Text, w)
		}
	}
	plain := &bedrockForm{Title: "Shop", Buttons: []formElement{{Text: "[VIP] Kit"}}}
	stripKitMarkers(plain)
	if plain.Buttons[0].Text != "[VIP] Kit" {
		t.Error("a form without the kit mark was changed")
	}
}
