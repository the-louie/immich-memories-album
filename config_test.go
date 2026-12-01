package main

import (
	"errors"
	"strings"
	"testing"
)

func load(t *testing.T, env map[string]string, yaml string) (Config, error) {
	t.Helper()
	return LoadConfig(func(k string) string { return env[k] }, func(p string) ([]byte, error) {
		if p == "/config/config.yaml" {
			return []byte(yaml), nil
		}
		if p == "/run/secrets/key" {
			return []byte("file-key\n"), nil
		}
		return nil, errors.New("no such file")
	})
}

var okEnv = map[string]string{"IMMICH_URL": "http://immich:2283/api/", "IMMICH_API_KEY": "k"}

func TestConfigDefaults(t *testing.T) {
	c, err := load(t, okEnv, "albums:\n  - name: Memories\n    rules: [{days: 3}]\n")
	if err != nil {
		t.Fatal(err)
	}
	a := c.Albums[0]
	if !a.Photos() || !a.Videos() || a.PerYearCap != 0 || *a.Rules[0].Days != 3 {
		t.Fatalf("%+v", a)
	}
	if c.ImmichURL.String() != "http://immich:2283" {
		t.Fatalf("url %s", c.ImmichURL)
	}
}

func TestConfigKeyFile(t *testing.T) {
	c, err := load(t, map[string]string{"IMMICH_URL": "http://i", "IMMICH_API_KEY_FILE": "/run/secrets/key"},
		"albums: [{name: M, rules: [{iso_week: true}]}]")
	if err != nil || c.APIKey != "file-key" {
		t.Fatalf("%v %q", err, c.APIKey)
	}
}

func TestConfigErrors(t *testing.T) {
	cases := map[string]struct {
		env  map[string]string
		yaml string
		want string
	}{
		"no url":         {map[string]string{"IMMICH_API_KEY": "k"}, "", "IMMICH_URL"},
		"bad url":        {map[string]string{"IMMICH_URL": "immich", "IMMICH_API_KEY": "k"}, "", "not an http"},
		"no key":         {map[string]string{"IMMICH_URL": "http://i"}, "", "IMMICH_API_KEY"},
		"no albums":      {okEnv, "albums: []", "no albums"},
		"no rules":       {okEnv, "albums: [{name: M}]", "at least one rule"},
		"both in rule":   {okEnv, "albums: [{name: M, rules: [{days: 1, iso_week: true}]}]", "not both"},
		"empty rule":     {okEnv, "albums: [{name: M, rules: [{}]}]", "needs days or iso_week"},
		"bad media":      {okEnv, "albums: [{name: M, rules: [{days: 1}], media: [audio]}]", "not photo or video"},
		"negative cap":   {okEnv, "albums: [{name: M, rules: [{days: 1}], per_year_cap: -1}]", "per_year_cap"},
		"unknown field":  {okEnv, "albums: [{name: M, rules: [{days: 1}], cap: 5}]", "field cap not found"},
		"duplicate":      {okEnv, "albums: [{name: M, rules: [{days: 1}]}, {name: M, rules: [{days: 2}]}]", "twice"},
		"no name or id":  {okEnv, "albums: [{rules: [{days: 1}]}]", "name or an id"},
		"days too large": {okEnv, "albums: [{name: M, rules: [{days: 400}]}]", "0..183"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := load(t, tc.env, tc.yaml)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error containing %q", err, tc.want)
			}
		})
	}
}
