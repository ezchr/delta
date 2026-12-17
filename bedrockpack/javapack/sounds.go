package javapack

import (
	"encoding/json"
	"path"
	"regexp"
	"strings"
)

// javaPath is what a Java resource path may be made of.
var javaPath = regexp.MustCompile(`^[a-z0-9_./-]+$`)

// SoundFiles are the Java pack files (for Input.Files) of the sounds a Bedrock pack defines
// itself: defs is its sounds/sound_definitions.json and read gives a file of the pack. Only Ogg
// files can be carried over; a definition whose files the pack does not have is left out.
func SoundFiles(defs []byte, read func(name string) ([]byte, bool)) map[string][]byte {
	type entry struct {
		Name     string  `json:"name"`
		Volume   float64 `json:"volume,omitempty"`
		Pitch    float64 `json:"pitch,omitempty"`
		Weight   int     `json:"weight,omitempty"`
		Stream   bool    `json:"stream,omitempty"`
		Distance int     `json:"attenuation_distance,omitempty"`
	}
	var in struct {
		Definitions map[string]struct {
			Max    float64           `json:"max_distance"`
			Sounds []json.RawMessage `json:"sounds"`
		} `json:"sound_definitions"`
	}
	if json.Unmarshal(stripJSON(defs), &in) != nil {
		return nil
	}
	out, events := map[string][]byte{}, map[string]map[string]any{}
	for id, d := range in.Definitions {
		var sounds []entry
		for _, raw := range d.Sounds {
			var s entry
			if json.Unmarshal(raw, &s.Name) != nil && json.Unmarshal(raw, &s) != nil {
				continue
			}
			src := strings.ToLower(strings.TrimSuffix(s.Name, path.Ext(s.Name)))
			b, ok := read(src + ".ogg")
			if !ok || !javaPath.MatchString(src) {
				continue
			}
			name := strings.TrimPrefix(src, "sounds/")
			out["assets/"+Namespace+"/sounds/"+name+".ogg"] = b
			s.Name, s.Distance = Namespace+":"+name, int(d.Max)
			sounds = append(sounds, s)
		}
		if len(sounds) > 0 {
			ns, name, ok := strings.Cut(strings.ToLower(id), ":")
			if !ok {
				ns, name = "minecraft", ns
			}
			if !javaPath.MatchString(name) || !javaPath.MatchString(ns) || strings.Contains(ns, "/") {
				continue // one bad name and the client drops the whole list
			}
			if events[ns] == nil {
				events[ns] = map[string]any{}
			}
			events[ns][name] = map[string]any{"sounds": sounds}
		}
	}
	for ns, e := range events {
		out["assets/"+ns+"/sounds.json"], _ = json.Marshal(e)
	}
	return out
}
