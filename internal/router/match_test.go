package router

import (
	"bytes"
	"log"
	"strings"
	"testing"

	"guise/internal/config"
)

func cfg(rules ...config.Rule) *config.Config {
	return &config.Config{Version: 1, Rules: rules}
}

func TestMatchFirstWins(t *testing.T) {
	c := cfg(
		config.Rule{ID: "1", Enabled: true, Pattern: `github\.com/foo`, ProfileDirectory: "Profile 3"},
		config.Rule{ID: "2", Enabled: true, Pattern: `github\.com`, ProfileDirectory: "Profile 9"},
	)
	got := Match(c, "https://github.com/foo", "")
	if !got.Matched || got.ProfileDirectory != "Profile 3" || got.Rule.ID != "1" {
		t.Errorf("first match should win: %+v", got)
	}
}

func TestMatchNoMatchMeansNoFlag(t *testing.T) {
	c := cfg(config.Rule{ID: "1", Enabled: true, Pattern: `github\.com/foo`, ProfileDirectory: "Profile 3"})
	got := Match(c, "https://github.com/bar", "")
	if got.Matched || got.ProfileDirectory != "" {
		t.Errorf("no rule should match → no flag: %+v", got)
	}
}

func TestMatchUnanchoredFootgun(t *testing.T) {
	// The documented foot-gun: github\.com/foo also catches github.com/foobar.
	c := cfg(config.Rule{ID: "1", Enabled: true, Pattern: `github\.com/foo`, ProfileDirectory: "Profile 3"})
	if !Match(c, "https://github.com/foobar", "").Matched {
		t.Error("unanchored pattern should match foobar")
	}
	// Anchoring with a boundary pins it.
	c2 := cfg(config.Rule{ID: "1", Enabled: true, Pattern: `github\.com/foo(/|$)`, ProfileDirectory: "Profile 3"})
	if Match(c2, "https://github.com/foobar", "").Matched {
		t.Error("anchored pattern should not match foobar")
	}
}

func TestMatchSkipsDisabled(t *testing.T) {
	c := cfg(
		config.Rule{ID: "1", Enabled: false, Pattern: `github\.com`, ProfileDirectory: "Profile 3"},
		config.Rule{ID: "2", Enabled: true, Pattern: `github\.com`, ProfileDirectory: "Profile 9"},
	)
	got := Match(c, "https://github.com/x", "")
	if got.Rule.ID != "2" {
		t.Errorf("disabled rule should be skipped: %+v", got)
	}
}

func TestMatchSkipsBrokenPattern(t *testing.T) {
	// A rule that fails to compile must not break routing; the next one wins.
	c := cfg(
		config.Rule{ID: "bad", Enabled: true, Pattern: `(unterminated`, ProfileDirectory: "Profile 3"},
		config.Rule{ID: "good", Enabled: true, Pattern: `example\.com`, ProfileDirectory: "Profile 1"},
	)
	got := Match(c, "https://example.com", "")
	if !got.Matched || got.Rule.ID != "good" {
		t.Errorf("broken pattern should be skipped: %+v", got)
	}
}

func TestMatchSkipsEmptyPattern(t *testing.T) {
	// An empty regex matches every URL; a blank (unfinished) rule must not
	// capture all routing and short-circuit the rules below it.
	c := cfg(
		config.Rule{ID: "blank", Enabled: true, Pattern: "", ProfileDirectory: "Profile 9"},
		config.Rule{ID: "real", Enabled: true, Pattern: `example\.com`, ProfileDirectory: "Profile 1"},
	)
	got := Match(c, "https://example.com", "")
	if !got.Matched || got.Rule.ID != "real" {
		t.Errorf("blank rule should be skipped, real rule should win: %+v", got)
	}
	// A blank rule alone yields no match → Chrome default.
	if Match(cfg(config.Rule{ID: "blank", Enabled: true, Pattern: ""}), "https://anything", "").Matched {
		t.Error("a lone blank rule should not match")
	}
}

func TestMatchCaseSensitiveByDefault(t *testing.T) {
	c := cfg(config.Rule{ID: "1", Enabled: true, Pattern: `GitHub`, ProfileDirectory: "Profile 3"})
	if Match(c, "https://github.com", "").Matched {
		t.Error("matching should be case-sensitive by default")
	}
	c2 := cfg(config.Rule{ID: "1", Enabled: true, Pattern: `(?i)GitHub`, ProfileDirectory: "Profile 3"})
	if !Match(c2, "https://github.com", "").Matched {
		t.Error("(?i) prefix should enable case-insensitive matching")
	}
}

func TestMatchNilConfig(t *testing.T) {
	// Match is exported and reuse-encouraged; a nil config must yield no match
	// rather than panic.
	if Match(nil, "https://github.com", "").Matched {
		t.Error("nil config should not match")
	}
}

func TestMatchSourceAndPatternIsAnd(t *testing.T) {
	// A rule with both a pattern and a source requires BOTH to match (§5.4).
	c := cfg(config.Rule{ID: "1", Enabled: true, Pattern: `github\.com`, Source: "slack", ProfileDirectory: "Work"})

	// Pattern matches and source matches → win.
	if got := Match(c, "https://github.com/x", "Slack.exe"); !got.Matched || got.Rule.ID != "1" {
		t.Errorf("pattern+source both match should win: %+v", got)
	}
	// Pattern matches but source does not → skip.
	if Match(c, "https://github.com/x", "chrome.exe").Matched {
		t.Error("source mismatch should not match even when the pattern does")
	}
	// Source matches but pattern does not → skip.
	if Match(c, "https://example.com/x", "Slack.exe").Matched {
		t.Error("pattern mismatch should not match even when the source does")
	}
}

func TestMatchSourceOnlyMatchesAnyURL(t *testing.T) {
	// A rule with only a source (no pattern) matches any URL from that app (§5.4),
	// even though a blank pattern is otherwise inert.
	c := cfg(config.Rule{ID: "1", Enabled: true, Source: "slack", ProfileDirectory: "Work"})
	if got := Match(c, "https://anything.example/x", "Slack.exe"); !got.Matched || got.ProfileDirectory != "Work" {
		t.Errorf("source-only rule should match any URL from that app: %+v", got)
	}
	// ...but not a click from a different app.
	if Match(c, "https://anything.example/x", "chrome.exe").Matched {
		t.Error("source-only rule should not match a click from another app")
	}
}

func TestMatchUndeterminableSourceFailsOpen(t *testing.T) {
	// An undeterminable source ("") can never satisfy a source predicate, so the
	// rule is skipped and matching continues to a sourceless fallback rule (§5.4).
	c := cfg(
		config.Rule{ID: "src", Enabled: true, Pattern: `github\.com`, Source: "slack", ProfileDirectory: "Work"},
		config.Rule{ID: "any", Enabled: true, Pattern: `github\.com`, ProfileDirectory: "Personal"},
	)
	got := Match(c, "https://github.com/x", "")
	if !got.Matched || got.Rule.ID != "any" {
		t.Errorf("undeterminable source should skip the source rule and fall through: %+v", got)
	}
}

func TestMatchSourceCaseInsensitiveSubstring(t *testing.T) {
	// Source is a case-insensitive substring of the image name, so "slack" matches
	// "Slack.exe" and a partial fragment matches too.
	c := cfg(config.Rule{ID: "1", Enabled: true, Source: "SLACK", ProfileDirectory: "Work"})
	for _, src := range []string{"Slack.exe", "slack.exe", "myslackhelper.exe"} {
		if !Match(c, "https://x.example", src).Matched {
			t.Errorf("source %q should match the case-insensitive substring rule", src)
		}
	}
	if Match(c, "https://x.example", "teams.exe").Matched {
		t.Error("a non-matching source should not match")
	}
}

func TestMatchSourcelessRuleIgnoresSource(t *testing.T) {
	// A rule with no source is unaffected by the resolved source — it matches on
	// the pattern alone, so existing configs behave identically (§5.4).
	c := cfg(config.Rule{ID: "1", Enabled: true, Pattern: `github\.com`, ProfileDirectory: "Work"})
	if got := Match(c, "https://github.com/x", "slack.exe"); !got.Matched {
		t.Errorf("a sourceless rule should match regardless of source: %+v", got)
	}
	if got := Match(c, "https://github.com/x", ""); !got.Matched {
		t.Errorf("a sourceless rule should match with no source too: %+v", got)
	}
}

func TestMatchBlankRuleInertEvenWithSourceResolved(t *testing.T) {
	// A rule with neither a pattern nor a source stays inert even when a source is
	// resolved — an empty regex must never hijack all routing.
	c := cfg(
		config.Rule{ID: "blank", Enabled: true, ProfileDirectory: "Whoops"},
		config.Rule{ID: "real", Enabled: true, Pattern: `example\.com`, ProfileDirectory: "Real"},
	)
	got := Match(c, "https://example.com", "slack.exe")
	if !got.Matched || got.Rule.ID != "real" {
		t.Errorf("fully blank rule should stay inert: %+v", got)
	}
}

func TestMatchModes(t *testing.T) {
	for _, tt := range []struct {
		mode, pattern, url string
		want               bool
	}{
		{"", `github\.com`, "https://notgithub.com/", true},
		{"regex", `github\.com`, "https://GitHub.com/", false},
		{"regex", `github\.com`, "https://github.com/foo", true},
		{"host", "github.com", "https://github.com/", true},
		{"host", "GitHub.com", "https://gist.github.com:443/foo", true},
		{"host", "github.com", "https://notgithub.com/", false},
		{"host", "github.com", "https://github.com@other.com/github.com", false},
		{"host", "github.com", "https://github.com.other.com/", false},
		{"host", "github.com", "https://github.com:bad/", false},
		{"host", "github.com", "https://github.com/%zz", true},
		{"host", "github.com", "https://github.com/#frag%zz", true},
		{"host", "github.com", "  https://github.com", true},
		{"host", "github.com", "https://github.com@other.com/%zz", false},
		{"host", "github.com", "https://other.com/?next=https://github.com", false},
		{"host", "build_server", "http://BUILD_SERVER:8080/", true},
		{"host", "my_host.example.com", "https://my_host.example.com/", true},
		{"host", "bücher.de", "https://shop.xn--bcher-kva.de/", true},
		{"host", "xn--bcher-kva.de", "https://BÜCHER.de/", true},
		{"host", "bücher.de", "https://notbücher.de/", false},
		{"host", "127.0.0.1", "http://127.0.0.1:8000/", true},
		{"host", "0.0.1", "http://127.0.0.1/", false},
		{"prefix", "https://a.b/+", "https://a.b/+foo", true},
		{"prefix", "https://a.b/", "https://axb/", false},
		{"prefix", "github.com", "https://github.com", false},
		{"wildcard", "*.github.com/*", "https://gist.github.com/a/b", true},
		{"wildcard", "*.github.com/*", "https://gistXgithub.com/", false},
		{"wildcard", "https://x/[a]+?", "https://x/[a]+é", true},
		{"wildcard", "https://x/?", "https://x/ab", false},
		{"wildcard", "https://x/?", "https://x/", false},
		{"wildcard", "github.com/*", "https://github.com/", false},
	} {
		t.Run(tt.mode+"/"+tt.url, func(t *testing.T) {
			c := cfg(config.Rule{Enabled: true, Match: tt.mode, Pattern: tt.pattern})
			if got := Match(c, tt.url, "").Matched; got != tt.want {
				t.Errorf("pattern %q matched = %v, want %v", tt.pattern, got, tt.want)
			}
		})
	}
}

func TestInvalidModeOrPatternFallsThrough(t *testing.T) {
	var logs bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(old)
	for _, tt := range []struct{ mode, pattern string }{
		{"unknown", ".*"}, {"unknown", ""}, {"regex", "["}, {"host", "*.github.com"},
		{"host", "github..com"}, {"host", "https://github.com"}, {"host", "github.com:443"},
		{"prefix", "https://x\n"}, {"wildcard", "*\x00"},
	} {
		logs.Reset()
		bad := config.Rule{ID: "bad", Enabled: true, Match: tt.mode, Pattern: tt.pattern, Source: "slack"}
		c := cfg(bad, config.Rule{ID: "next", Enabled: true, Match: "host", Pattern: "github.com", Source: "slack"})
		got := Resolve(c, "https://github.com", "Slack.exe")
		if ValidatePattern(bad) == nil || got.Rule != &c.Rules[1] || !strings.Contains(logs.String(), "skipping rule bad") {
			t.Errorf("%+v: got rule %+v, logs %q", bad, got.Rule, logs.String())
		}
	}
}

func TestHostErrorIdentifiesCharacter(t *testing.T) {
	err := ValidatePattern(config.Rule{Match: "host", Pattern: "*.github.com"})
	if err == nil || !strings.Contains(err.Error(), "*") {
		t.Fatalf("want diagnostic naming *, got %v", err)
	}
}
