package bridge

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Forms made for a JSON UI pack (the jsonui-kit: Season 2's menus) carry markers that its pack
// reads and hides: a router mark in the title ("§j§l:<screen>;1", "§j§u:<screen>;") and tokens in
// front of texts ("[P]", "[N]", "[p20]", "[T1][TO]"). When such a form is shown as the plain
// dialog (no drawn screen: the pack is not loaded), they are taken out, as the pack would.

var (
	kitTitleMark = regexp.MustCompile(`§j§[a-z]:[^;]*;1?`)
	kitTokens    = regexp.MustCompile(`^(?:§[0-9a-v])*(?:\[[A-Za-z]{1,2}[0-9]*\])+`)
)

// isKitForm reports whether a form carries the kit's router mark.
func isKitForm(bf *bedrockForm) bool { return strings.Contains(string(bf.Title), "§j§") }

// stripKitText takes the kit's tokens off the front of every line of s.
func stripKitText(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if m := kitTokens.FindString(l); m != "" {
			// keep colour codes that came before the tokens
			lead := m[:strings.Index(m, "[")]
			lines[i] = lead + l[len(m):]
		}
	}
	return strings.Join(lines, "\n")
}

// stripKitMarkers cleans a kit form for the plain dialog.
func stripKitMarkers(bf *bedrockForm) {
	if !isKitForm(bf) {
		return
	}
	bf.Title = formText(kitTitleMark.ReplaceAllString(string(bf.Title), ""))
	var content string
	if json.Unmarshal(bf.Content, &content) == nil {
		if b, err := json.Marshal(stripKitText(content)); err == nil {
			bf.Content = b
		}
	}
	for _, list := range [][]formElement{bf.Buttons, bf.Elements} {
		for i := range list {
			list[i].Text = formText(stripKitText(string(list[i].Text)))
		}
	}
	bf.Button1 = formText(stripKitText(string(bf.Button1)))
	bf.Button2 = formText(stripKitText(string(bf.Button2)))
}
