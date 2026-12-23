package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
)

// Settings are the preferences that the web interface edits.
type Settings struct {
	// Formats lists the offered formats. The first one is the default.
	Formats []string `json:"formats"`
	// Quality limits the resolution of video downloads.
	Quality string `json:"quality"`
	// AutoTags looks up music metadata online for audio downloads.
	AutoTags bool `json:"autoTags"`
	// Organize moves tagged audio files to Artist/Album/Title.
	Organize bool `json:"organize"`
}

func defaultSettings() Settings {
	return Settings{Formats: []string{"mp3", "m4a", "opus", "mp4"}, Quality: "best", AutoTags: true, Organize: true}
}

func (s Settings) validate() error {
	if len(s.Formats) == 0 {
		return errors.New("mindestens ein Format muss aktiv sein")
	}
	for i, f := range s.Formats {
		if !slices.Contains(formats, f) || slices.Contains(s.Formats[:i], f) {
			return fmt.Errorf("ungültiges Format %q", f)
		}
	}
	if !slices.Contains(qualities, s.Quality) {
		return errors.New("ungültige Qualität")
	}
	return nil
}

type SettingsStore struct {
	path string
	mu   sync.RWMutex
	s    Settings
}

// LoadSettings uses the defaults until the file exists.
func LoadSettings(path string) (*SettingsStore, error) {
	st := &SettingsStore{path: path, s: defaultSettings()}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &st.s); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if err := st.s.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return st, nil
}

func (st *SettingsStore) Get() Settings {
	st.mu.RLock()
	defer st.mu.RUnlock()
	s := st.s
	s.Formats = slices.Clone(s.Formats)
	return s
}

func (st *SettingsStore) Set(s Settings) error {
	if err := s.validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	tmp := st.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, st.path); err != nil {
		return err
	}
	st.s = s
	return nil
}
