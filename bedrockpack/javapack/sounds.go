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
	var list map[string]json.RawMessage
	if json.Unmarshal(stripJSON(defs), &list) != nil {
		return nil
	}
	if raw, ok := list["sound_definitions"]; ok { // else the old layout: the events at the top
		list = nil
		if json.Unmarshal(raw, &list) != nil {
			return nil
		}
	}
	out, events := map[string][]byte{}, map[string]map[string]any{}
	for _, id := range sortedKeys(list) {
		var d struct {
			Max    any               `json:"max_distance"`
			Sounds []json.RawMessage `json:"sounds"`
		}
		if json.Unmarshal(list[id], &d) != nil {
			continue // costs only itself
		}
		var sounds []entry
		for _, raw := range d.Sounds {
			var s entry
			if json.Unmarshal(raw, &s.Name) != nil {
				var o map[string]any
				if json.Unmarshal(raw, &o) != nil {
					continue
				}
				s.Name, _ = o["name"].(string)
				s.Stream, _ = o["stream"].(bool)
				if v, ok := o["volume"].(float64); ok {
					s.Volume = max(v, 0.0001) // Java refuses 0, which is how a pack mutes a sound
				}
				if v, ok := o["pitch"].(float64); ok && v > 0 {
					s.Pitch = v
				}
				if v, ok := o["weight"].(float64); ok && v >= 1 {
					s.Weight = int(v)
				}
			}
			src := strings.ToLower(s.Name)
			switch ext := path.Ext(src); ext { // a name may have a dot of its own
			case ".ogg", ".wav", ".fsb", ".mp3":
				src = strings.TrimSuffix(src, ext)
			}
			b, ok := read(src + ".ogg")
			if !ok || !javaPath.MatchString(src) {
				continue
			}
			name := strings.TrimPrefix(src, "sounds/")
			out["assets/"+Namespace+"/sounds/"+name+".ogg"] = b
			s.Name = Namespace + ":" + name
			if v, ok := d.Max.(float64); ok && v > 0 {
				s.Distance = int(v)
			}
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

// EntitySound is the sound an entity event plays.
type EntitySound struct {
	Name           string // Java sound event ("minecraft:mob.x" for a Bedrock name without one)
	Volume         float32
	Pitch, PitchHi float32 // a random pitch between them
}

// sounds carries the packs' own sounds over: their Ogg files and sound events (later packs win),
// and the entity event sounds of their sounds.json.
func (b *builder) sounds() {
	for _, s := range b.in.Packs {
		if defs, ok := s.File("sounds/sound_definitions.json"); ok {
			for n, f := range SoundFiles(defs, s.File) {
				if strings.HasSuffix(n, "/sounds.json") {
					if old, ok := b.files[n]; ok {
						f = mergeSoundsJSON(old, f)
					}
				}
				b.files[n] = f
			}
		}
		raw, ok := s.File("sounds.json")
		if !ok {
			continue
		}
		var in struct {
			EntitySounds struct {
				Entities map[string]struct {
					Volume any            `json:"volume"`
					Pitch  any            `json:"pitch"`
					Events map[string]any `json:"events"`
				} `json:"entities"`
			} `json:"entity_sounds"`
		}
		if json.Unmarshal(stripJSON(raw), &in) != nil {
			continue
		}
		for id, e := range in.EntitySounds.Entities {
			for ev, v := range e.Events {
				es := EntitySound{Volume: 1, Pitch: 1, PitchHi: 1}
				soundRange(e.Volume, &es.Volume, nil)
				soundRange(e.Pitch, &es.Pitch, &es.PitchHi)
				switch t := v.(type) {
				case string:
					es.Name = t
				case map[string]any:
					es.Name, _ = t["sound"].(string)
					soundRange(t["volume"], &es.Volume, nil)
					soundRange(t["pitch"], &es.Pitch, &es.PitchHi)
				}
				if es.Name == "" {
					continue
				}
				if b.res.EntitySounds == nil {
					b.res.EntitySounds = map[string]map[string]EntitySound{}
				}
				id := strings.ToLower(id)
				if b.res.EntitySounds[id] == nil {
					b.res.EntitySounds[id] = map[string]EntitySound{}
				}
				b.res.EntitySounds[id][ev] = es
			}
		}
	}
}

// soundRange reads a number or a [low, high] pair.
func soundRange(v any, lo, hi *float32) {
	switch t := v.(type) {
	case float64:
		*lo = float32(t)
		if hi != nil {
			*hi = float32(t)
		}
	case []any:
		if len(t) == 2 {
			a, _ := t[0].(float64)
			c, _ := t[1].(float64)
			*lo = float32(a)
			if hi != nil {
				*hi = float32(c)
			}
		}
	}
}

// mergeSoundsJSON puts the events of b over a's.
func mergeSoundsJSON(a, b []byte) []byte {
	var m, n map[string]any
	if json.Unmarshal(a, &m) != nil {
		return b
	}
	if json.Unmarshal(b, &n) != nil {
		return a
	}
	for k, v := range n {
		m[k] = v
	}
	out, _ := json.Marshal(m)
	return out
}
