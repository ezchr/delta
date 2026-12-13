package bridge

import (
	"strings"

	jitem "github.com/ezchr/go-mcjava/item"
)

// Bedrock text with line breaks: a lang entry may write a literal "\n", which Bedrock shows as a
// line break, and names and titles may hold real ones. Java item names, the action bar, titles,
// boss bars and scoreboards are one line: an item name's other lines go to the lore, and the
// others are joined with a space.

// bedrockLines splits Bedrock text into its lines (a literal "\n" is a break too). Each line after
// the first starts with the § codes in effect at the end of the one before, so it keeps its look.
func bedrockLines(s string) []string {
	s = strings.ReplaceAll(s, `\n`, "\n")
	if !strings.Contains(s, "\n") {
		return []string{s}
	}
	lines := strings.Split(s, "\n")
	var colour, format string
	for i, l := range lines {
		if i > 0 && colour+format != "" {
			lines[i] = colour + format + l
		}
		r := []rune(l)
		for j := 0; j+1 < len(r); j++ {
			if r[j] != '§' {
				continue
			}
			c := r[j+1]
			switch {
			case c == 'r':
				colour, format = "", ""
			case c == 'k' || c == 'l' || c == 'o':
				format += "§" + string(c)
			default:
				colour, format = "§"+string(c), ""
			}
			j++
		}
	}
	return lines
}

// oneLine is Bedrock text for a one-line Java component: its lines joined with a space.
func oneLine(s string) string {
	s = strings.ReplaceAll(s, `\n`, "\n")
	if !strings.Contains(s, "\n") {
		return s
	}
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\n", " \n ")), " ")
}

// itemNameLines is a Bedrock item name for Java: the first line as the name, the others as lore
// lines (to go above any lore of the item's own).
func itemNameLines(s string) (jitem.Text, []jitem.Text) {
	lines := bedrockLines(s)
	var lore []jitem.Text
	for _, l := range lines[1:] {
		lore = append(lore, itemText(l, false))
	}
	return itemText(lines[0], true), lore
}
