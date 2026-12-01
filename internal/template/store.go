package template

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Store keeps compiled templates on disk, one JSON file per format key.
//
// The point of a local store is that the model runs once, online; every later
// receipt is parsed offline from data that is already on the box. A venue with
// no internet keeps working, and so does one whose subscription lapsed.
type Store struct {
	dir string
}

// validKey guards the filename: keys come from the server and from receipt
// content, and must never escape the template directory.
var validKey = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// NewStore returns a store rooted at dir. An empty dir disables the store.
func NewStore(dir string) *Store {
	return &Store{dir: dir}
}

// Dir reports the template directory (empty when disabled).
func (s *Store) Dir() string {
	if s == nil {
		return ""
	}
	return s.dir
}

// Enabled reports whether the store can be written to.
func (s *Store) Enabled() bool {
	return s != nil && s.dir != ""
}

// Path returns the file for a key.
func (s *Store) Path(key string) string {
	if !s.Enabled() {
		return ""
	}
	return filepath.Join(s.dir, key+".json")
}

// Load reads and compiles the template for a format key. A missing file is not
// an error: it means this format has not been learned yet.
func (s *Store) Load(key string) (*Compiled, bool) {
	if !s.Enabled() || !validKey.MatchString(key) {
		return nil, false
	}
	data, err := os.ReadFile(s.Path(key))
	if err != nil {
		return nil, false
	}
	var t Template
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, false
	}
	c, err := Compile(t)
	if err != nil {
		return nil, false
	}
	return c, true
}

// Save writes a template atomically, so a crash mid-write cannot leave a
// half-template that would parse money wrongly.
func (s *Store) Save(t Template) error {
	if !s.Enabled() {
		return fmt.Errorf("template: store disabled")
	}
	key := t.FormatKey
	if key == "" {
		return fmt.Errorf("template: format_key is required to save")
	}
	if !validKey.MatchString(key) {
		return fmt.Errorf("template: invalid format key %q", key)
	}
	if _, err := Compile(t); err != nil {
		return err
	}

	if err := os.MkdirAll(s.dir, 0o750); err != nil {
		return err
	}
	body, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.Path(key) + ".tmp"
	if err := os.WriteFile(tmp, body, 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, s.Path(key))
}

// SaveDescriptor stores a template as returned by the server. The descriptor is
// opaque to the agent until decoded, so unknown fields are preserved on disk but
// ignored when compiling.
func (s *Store) SaveDescriptor(key string, descriptor map[string]interface{}) (*Compiled, error) {
	if descriptor == nil {
		return nil, fmt.Errorf("template: empty descriptor")
	}
	body, err := json.Marshal(descriptor)
	if err != nil {
		return nil, err
	}
	var t Template
	if err := json.Unmarshal(body, &t); err != nil {
		return nil, fmt.Errorf("template: decode descriptor: %w", err)
	}
	if t.FormatKey == "" {
		t.FormatKey = key
	}
	if t.FormatKey != key {
		return nil, fmt.Errorf("template: descriptor is for %q, not %q", t.FormatKey, key)
	}
	if err := s.Save(t); err != nil {
		return nil, err
	}
	return Compile(t)
}

// Keys lists the learned formats, sorted.
func (s *Store) Keys() ([]string, error) {
	if !s.Enabled() {
		return nil, nil
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var keys []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		keys = append(keys, strings.TrimSuffix(name, ".json"))
	}
	sort.Strings(keys)
	return keys, nil
}
