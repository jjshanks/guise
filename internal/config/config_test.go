package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadMissingReturnsDefault(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load on missing config: %v", err)
	}
	if cfg.Version != SchemaVersion {
		t.Errorf("version = %d, want %d", cfg.Version, SchemaVersion)
	}
	if len(cfg.Rules) != 0 {
		t.Errorf("rules = %d, want 0", len(cfg.Rules))
	}
}

func TestLoadMalformedReturnsDefaultAndError(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err == nil {
		t.Fatal("expected error on malformed config")
	}
	if cfg == nil || len(cfg.Rules) != 0 {
		t.Errorf("expected non-nil default config on malformed input, got %+v", cfg)
	}
}

func TestLoadAcceptsUTF8BOM(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	data := "\xef\xbb\xbf" + `{"version":1,"rules":[{"id":"a","enabled":true,"pattern":"x"}]}`
	if err := os.WriteFile(Path(), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load with BOM: %v", err)
	}
	if len(cfg.Rules) != 1 || cfg.Rules[0].ID != "a" {
		t.Errorf("rules = %+v, want the one configured rule", cfg.Rules)
	}
}

func TestSaveDoesNotMutateInput(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	cfg := &Config{Rules: []Rule{}} // Version intentionally left at 0.
	if err := Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if cfg.Version != 0 {
		t.Errorf("Save mutated caller's Version to %d, want it left at 0", cfg.Version)
	}
}

func TestSaveLoadRoundTripAtomic(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	want := &Config{
		Version:    SchemaVersion,
		ChromePath: `C:\chrome.exe`,
		Rules: []Rule{
			{ID: "a", Enabled: true, Pattern: `github\.com/foo`, ProfileDirectory: "Profile 3", Comment: "gh"},
			{ID: "b", Enabled: false, Pattern: `mail\.google\.com`, ProfileDirectory: "Profile 1"},
		},
	}
	if err := Save(want); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// No temp files left behind after an atomic save.
	entries, _ := os.ReadDir(Dir())
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".tmp" || filepath.Base(e.Name()) != "config.json" {
			t.Errorf("leftover file after save: %s", e.Name())
		}
	}

	got, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("round trip mismatch:\n got %s\nwant %s", gotJSON, wantJSON)
	}
}

func TestSaveLoadRoundTripRewrites(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	want := &Config{
		Version: SchemaVersion,
		Rules:   []Rule{},
		Rewrites: []Rewrite{
			{ID: "x", Enabled: true, Find: "x.com", Replace: "xcancel.com", Comment: "nitter-style"},
			{ID: "late", Enabled: true, Find: "a.com", Replace: "b.com", Delayed: true},
		},
	}
	if err := Save(want); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(got.Rewrites) != 2 {
		t.Fatalf("got %d rewrites, want 2", len(got.Rewrites))
	}
	if got.Rewrites[0].Find != "x.com" || got.Rewrites[0].Replace != "xcancel.com" || got.Rewrites[0].Delayed {
		t.Errorf("rewrite[0] round trip wrong: %+v", got.Rewrites[0])
	}
	if !got.Rewrites[1].Delayed {
		t.Errorf("rewrite[1] should be delayed: %+v", got.Rewrites[1])
	}
}

func TestSaveLoadRoundTripProfileMatch(t *testing.T) {
	// The per-rule account matcher (§4.1, #22) round-trips, and a rule without one
	// omits the key so existing configs stay byte-identical.
	t.Setenv("APPDATA", t.TempDir())
	want := &Config{
		Version: SchemaVersion,
		Rules: []Rule{
			{ID: "a", Enabled: true, Pattern: `acme\.com`, ProfileMatch: &ProfileMatch{Email: "joe@acme.com"}, Comment: "by email"},
			{ID: "b", Enabled: true, Pattern: `corp`, ProfileMatch: &ProfileMatch{HostedDomain: "acme.com"}},
			{ID: "c", Enabled: true, Pattern: `github\.com`, ProfileDirectory: "Profile 2"},
		},
	}
	if err := Save(want); err != nil {
		t.Fatalf("Save: %v", err)
	}

	data, err := os.ReadFile(Path())
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	// Exactly two "profile_match" keys on disk — rules a and b; rule c omits it.
	if n := strings.Count(string(data), `"profile_match"`); n != 2 {
		t.Errorf("expected 2 profile_match keys on disk, got %d:\n%s", n, data)
	}

	got, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if m := got.Rules[0].ProfileMatch; m.IsZero() || m.Email != "joe@acme.com" {
		t.Errorf("email match did not round-trip: %+v", m)
	}
	if m := got.Rules[1].ProfileMatch; m.IsZero() || m.HostedDomain != "acme.com" {
		t.Errorf("hosted-domain match did not round-trip: %+v", m)
	}
	if !got.Rules[2].ProfileMatch.IsZero() {
		t.Errorf("directory-bound rule should load with no profile_match, got %+v", got.Rules[2].ProfileMatch)
	}
}

func TestLoadNormalizesNilRewrites(t *testing.T) {
	// A config written before rewrites existed has no "rewrites" key; Load must
	// surface an empty (non-nil) slice so the editor and router never see nil.
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(), []byte(`{"version":1,"rules":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Rewrites == nil {
		t.Error("Rewrites should be normalized to an empty slice, got nil")
	}
}

func TestSaveLoadRoundTripSource(t *testing.T) {
	// The per-rule source matcher (§5.4, #16) round-trips, and a rule without one
	// omits the key so existing configs stay byte-identical.
	t.Setenv("APPDATA", t.TempDir())
	want := &Config{
		Version: SchemaVersion,
		Rules: []Rule{
			{ID: "a", Enabled: true, Source: "slack", ProfileDirectory: "Profile 1", Comment: "Slack → Work"},
			{ID: "b", Enabled: true, Pattern: `github\.com`, ProfileDirectory: "Profile 2"},
		},
	}
	if err := Save(want); err != nil {
		t.Fatalf("Save: %v", err)
	}

	data, err := os.ReadFile(Path())
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	// Exactly one "source" key on disk — the rule that set it; the omitempty rule
	// must not write an empty "source".
	if n := strings.Count(string(data), `"source"`); n != 1 {
		t.Errorf("expected 1 source key on disk, got %d:\n%s", n, data)
	}

	got, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Rules[0].Source != "slack" {
		t.Errorf("source did not round-trip: got %q, want slack", got.Rules[0].Source)
	}
	if got.Rules[1].Source != "" {
		t.Errorf("sourceless rule should load with empty source, got %q", got.Rules[1].Source)
	}
}

func TestConcurrentUpdatesPreserveBothSettings(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	errs := make(chan error, 2)
	go func() { errs <- Update(func(c *Config) { c.SetAutoUpdate(false) }) }()
	go func() { errs <- Update(func(c *Config) { c.Rules = []Rule{{ID: "work"}} }) }()
	for range 2 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	c, err := Load()
	if err != nil || c.AutoUpdateEnabled() || len(c.Rules) != 1 || c.Rules[0].ID != "work" {
		t.Fatalf("lost a setting: %+v, %v", c, err)
	}
}

func TestUpdatePreservesBrokenFile(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	if err := os.MkdirAll(Dir(), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(), []byte("{bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Update(func(c *Config) { c.SetAutoUpdate(false) }); err == nil {
		t.Fatal("expected load error")
	}
	if b, err := os.ReadFile(Path()); err != nil || string(b) != "{bad" {
		t.Fatalf("original changed: %q, %v", b, err)
	}
}
