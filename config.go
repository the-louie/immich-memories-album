package main

import (
	"fmt"
	"net/url"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// Rule is one date rule. Exactly one of Days or ISOWeek is set.
type Rule struct {
	Days    *int `yaml:"days"`     // today's date ±Days in earlier years
	ISOWeek bool `yaml:"iso_week"` // this ISO week number in earlier years
}

// AlbumConfig is one managed album.
type AlbumConfig struct {
	Name          string   `yaml:"name"`
	ID            string   `yaml:"id"`
	Rules         []Rule   `yaml:"rules"`
	IncludeAlbums []string `yaml:"include_albums"`
	ExcludeAlbums []string `yaml:"exclude_albums"`
	IncludePeople []string `yaml:"include_people"`
	ExcludePeople []string `yaml:"exclude_people"`
	Media         []string `yaml:"media"`
	PerYearCap    int      `yaml:"per_year_cap"`
	OldestYear    int      `yaml:"oldest_year"`
}

// Config is the whole configuration: secrets from env, albums from YAML.
type Config struct {
	ImmichURL *url.URL
	APIKey    string
	Albums    []AlbumConfig
}

func (a AlbumConfig) Photos() bool { return contains(a.Media, "photo") }
func (a AlbumConfig) Videos() bool { return contains(a.Media, "video") }

func (a AlbumConfig) Label() string {
	if a.Name != "" {
		return a.Name
	}
	return a.ID
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// LoadConfig reads env through getenv and the YAML file through readFile.
func LoadConfig(getenv func(string) string, readFile func(string) ([]byte, error)) (Config, error) {
	var c Config
	raw := strings.TrimSpace(getenv("IMMICH_URL"))
	if raw == "" {
		return c, fmt.Errorf("IMMICH_URL is required")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return c, fmt.Errorf("IMMICH_URL %q is not an http(s) URL", raw)
	}
	u.Path = strings.TrimSuffix(strings.TrimSuffix(u.Path, "/"), "/api")
	c.ImmichURL = u

	c.APIKey = strings.TrimSpace(getenv("IMMICH_API_KEY"))
	if f := getenv("IMMICH_API_KEY_FILE"); c.APIKey == "" && f != "" {
		b, err := readFile(f)
		if err != nil {
			return c, fmt.Errorf("IMMICH_API_KEY_FILE: %w", err)
		}
		c.APIKey = strings.TrimSpace(string(b))
	}
	if c.APIKey == "" {
		return c, fmt.Errorf("IMMICH_API_KEY (or IMMICH_API_KEY_FILE) is required")
	}

	path := getenv("CONFIG_FILE")
	if path == "" {
		path = "/config/config.yaml"
	}
	b, err := readFile(path)
	if err != nil {
		return c, fmt.Errorf("config file: %w", err)
	}
	var file struct {
		Albums []AlbumConfig `yaml:"albums"`
	}
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	if err := dec.Decode(&file); err != nil {
		return c, fmt.Errorf("config file %s: %w", path, err)
	}
	if len(file.Albums) == 0 {
		return c, fmt.Errorf("config file %s: no albums", path)
	}
	seen := map[string]bool{}
	for i := range file.Albums {
		a := &file.Albums[i]
		if err := a.normalise(); err != nil {
			return c, fmt.Errorf("config file %s: album %d (%s): %w", path, i+1, a.Label(), err)
		}
		if seen[a.Label()] {
			return c, fmt.Errorf("config file %s: album %q listed twice", path, a.Label())
		}
		seen[a.Label()] = true
	}
	c.Albums = file.Albums
	return c, nil
}

func (a *AlbumConfig) normalise() error {
	if a.Name == "" && a.ID == "" {
		return fmt.Errorf("needs a name or an id")
	}
	if len(a.Rules) == 0 {
		return fmt.Errorf("needs at least one rule")
	}
	for i, r := range a.Rules {
		switch {
		case r.Days != nil && r.ISOWeek:
			return fmt.Errorf("rule %d: use either days or iso_week, not both", i+1)
		case r.Days == nil && !r.ISOWeek:
			return fmt.Errorf("rule %d: needs days or iso_week", i+1)
		case r.Days != nil && (*r.Days < 0 || *r.Days > 183):
			return fmt.Errorf("rule %d: days must be 0..183", i+1)
		}
	}
	if len(a.Media) == 0 {
		a.Media = []string{"photo", "video"}
	}
	for _, m := range a.Media {
		if m != "photo" && m != "video" {
			return fmt.Errorf("media: %q is not photo or video", m)
		}
	}
	if a.PerYearCap < 0 {
		return fmt.Errorf("per_year_cap must be 0 (no cap) or more")
	}
	return nil
}

func osReadFile(p string) ([]byte, error) { return os.ReadFile(p) }
