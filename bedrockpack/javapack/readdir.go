package javapack

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ReadDir reads an unpacked Bedrock pack (the folder holding manifest.json), for tools and
// tests: the bridge gets its packs from the server as zips (ReadSource).
func ReadDir(dir string) (*Source, error) {
	s := &Source{files: map[string][]byte{}}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		own := filepath.ToSlash(rel)
		name := strings.ToLower(own)
		if unusedFile(name) {
			return nil
		}
		if info, err := d.Info(); err != nil || info.Size() > maxFileSize {
			return nil
		}
		if readLater(name) {
			s.setLater(name, func() ([]byte, error) { return os.ReadFile(p) })
			s.keep(name, own)
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		s.files[name] = b
		s.keep(name, own)
		return nil
	})
	if err != nil {
		return nil, err
	}
	var m struct {
		Header struct {
			Name, UUID string
		} `json:"header"`
	}
	if b, ok := s.files["manifest.json"]; ok {
		_ = json.Unmarshal(stripJSON(b), &m)
	}
	s.Name, s.UUID = m.Header.Name, m.Header.UUID
	return s, nil
}

// AddMissing puts a file into the pack when it has none by that path (the game's texts for a
// game_ui folder copied without them).
func (s *Source) AddMissing(name string, b []byte) {
	name = strings.ToLower(name)
	if _, ok := s.files[name]; !ok {
		s.files[name] = b
	}
}
