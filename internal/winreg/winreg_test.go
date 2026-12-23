//go:build windows

package winreg

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestCommandQuoting(t *testing.T) {
	got := command(`C:\Program Files\Guise\guise.exe`)
	want := `"C:\Program Files\Guise\guise.exe" "%1"`
	if got != want {
		t.Errorf("command = %q, want %q", got, want)
	}
}

func TestExeFromCommand(t *testing.T) {
	tests := []struct {
		name string
		cmd  string
		want string
	}{
		{"quoted with arg", `"C:\Program Files\App\app.exe" "%1"`, `C:\Program Files\App\app.exe`},
		{"unquoted with arg", `C:\Apps\app.exe "%1"`, `C:\Apps\app.exe`},
		{"bare exe", `C:\Apps\app.exe`, `C:\Apps\app.exe`},
		{"leading space", `  "C:\Apps\app.exe" "%1"`, `C:\Apps\app.exe`},
		{"empty", ``, ``},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := exeFromCommand(tt.cmd); got != tt.want {
				t.Errorf("exeFromCommand(%q) = %q, want %q", tt.cmd, got, tt.want)
			}
		})
	}

	// An env-var-prefixed path is expanded so it can be stat'd. %SystemRoot% is
	// always set on Windows, so the result must start with its expansion.
	if got := exeFromCommand(`%SystemRoot%\system32\app.exe`); !strings.Contains(got, `\system32\app.exe`) || strings.Contains(got, "%") {
		t.Errorf("exeFromCommand env expansion = %q, want %%SystemRoot%% expanded", got)
	}
}

// TestDecideDefault drives the pure default-browser verdict (#9) without the
// registry, using a fake resolver mapping ProgID→handler exe. It is the verdict
// IsDefault delegates to once it has read the two https keys.
func TestDecideDefault(t *testing.T) {
	const exe = `C:\Apps\Guise\guise.exe`
	// resolve mimics handlerExe: GuiseHTML and a repaired alias launch the
	// current exe; ChromeHTML launches Chrome; the stale alias launches a
	// since-deleted binary; an unknown ProgID resolves to nothing.
	resolve := func(pid string) string {
		switch pid {
		case "GuiseHTML", "URLRouterHTML-repaired":
			return exe
		case "ChromeHTML":
			return `C:\Program Files\Google\Chrome\Application\chrome.exe`
		case "URLRouterHTML-stale":
			return `C:\Old\urlrouter\urlrouter.exe` // deleted; handlerExe would still parse it
		default:
			return ""
		}
	}
	tests := []struct {
		name   string
		uc     string
		latest string
		want   bool
	}{
		{"both empty", "", "", false},
		{"guise, no latest (older win11)", "GuiseHTML", "", true},
		{"guise + stale latest (bug, pre-repair)", "GuiseHTML", "URLRouterHTML-stale", false},
		{"guise + repaired alias latest (post #8 repair)", "GuiseHTML", "URLRouterHTML-repaired", true},
		{"chrome chosen", "ChromeHTML", "ChromeHTML", false},
		// UserChoiceLatest is authoritative when present: a valid Latest=guise is
		// default even when UserChoice is empty or stale-foreign (24H2, #29).
		{"userchoice empty, latest guise", "", "GuiseHTML", true},
		{"stale chrome userchoice, latest guise (24H2 #29)", "ChromeHTML", "GuiseHTML", true},
		{"guise + unresolvable latest", "GuiseHTML", "GhostHTML", false},
		{"repaired alias in both slots", "URLRouterHTML-repaired", "URLRouterHTML-repaired", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := decideDefault(exe, tt.uc, tt.latest, resolve); got != tt.want {
				t.Errorf("decideDefault(uc=%q, latest=%q) = %v, want %v", tt.uc, tt.latest, got, tt.want)
			}
		})
	}
}

// TestDecideHealth drives the pure watchdog verdict (§3.5, #14) without the
// registry, reusing the decideDefault resolver convention: a ProgID resolves to
// the exe its HKCU class command would launch, or "" when it has no HKCU class
// (a system handler like ChromeHTML/MSEdgeHTM in HKLM).
func TestDecideHealth(t *testing.T) {
	const exe = `C:\Apps\Guise\guise.exe`
	resolve := func(pid string) string {
		switch pid {
		case "GuiseHTML", "URLRouterHTML-repaired":
			return exe // launches the current exe
		case "GuiseHTML-stale", "URLRouterHTML-stale":
			return `C:\Old\guise\guise.exe` // guise-owned class, but stale path
		case "RenamedAlias-dead":
			return `C:\Old\urlrouter\urlrouter.exe` // deleted
		case "FirefoxURL-308046B0AF4A39CB":
			return `C:\Users\me\AppData\Local\Mozilla Firefox\firefox.exe` // per-user install
		case "ChromeHTML", "MSEdgeHTM":
			return "" // system-managed: no HKCU class command to repoint
		default:
			return ""
		}
	}
	deleted := func(path string) bool { return strings.Contains(path, `\urlrouter\`) }
	tests := []struct {
		name   string
		uc     string
		latest string
		want   Health
	}{
		{"both empty", "", "", HealthNotDefault},
		{"guise, no latest", "GuiseHTML", "", HealthDefault},
		{"guise in both", "GuiseHTML", "GuiseHTML", HealthDefault},
		{"repaired alias counts as default", "GuiseHTML", "URLRouterHTML-repaired", HealthDefault},
		// UserChoiceLatest is authoritative: a stale-foreign UserChoice neither
		// makes guise non-default nor blocks repair when Latest is guise (#29).
		{"stale chrome uc, latest guise (24H2 #29)", "ChromeHTML", "GuiseHTML", HealthDefault},
		{"chrome uc, stale guise-owned latest (#29 repairable)", "ChromeHTML", "GuiseHTML-stale", HealthRepairable},
		{"stale latest, guise-owned", "GuiseHTML", "GuiseHTML-stale", HealthRepairable},
		{"stale legacy alias in both", "URLRouterHTML-stale", "URLRouterHTML-stale", HealthRepairable},
		{"alias whose exe is gone", "", "RenamedAlias-dead", HealthRepairable},
		{"per-user firefox chosen", "GuiseHTML", "FirefoxURL-308046B0AF4A39CB", HealthNotDefault},
		{"reverted to edge", "MSEdgeHTM", "MSEdgeHTM", HealthNotDefault},
		{"guise uc, edge latest wins", "GuiseHTML", "MSEdgeHTM", HealthNotDefault},
		{"unknown progid (no class)", "GhostHTML", "", HealthNotDefault},
		{"stale uc, edge latest", "GuiseHTML-stale", "MSEdgeHTM", HealthNotDefault},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := decideHealth(exe, tt.uc, tt.latest, resolve, deleted); got != tt.want {
				t.Errorf("decideHealth(uc=%q, latest=%q) = %v, want %v", tt.uc, tt.latest, got, tt.want)
			}
		})
	}
}

// TestCanRepoint covers the guard that keeps the watchdog off other browsers'
// per-user classes (§3.5).
func TestCanRepoint(t *testing.T) {
	present := func(string) bool { return false }
	gone := func(string) bool { return true }
	tests := []struct {
		name    string
		pid     string
		handler string
		deleted func(string) bool
		want    bool
	}{
		{"own progid, any existing target", "GuiseHTML", `C:\A\other.exe`, present, true},
		{"own progid, unparseable command", "GuiseHTML", "", present, true},
		{"alias to another guise copy", "URLRouterHTML", `C:\Old\Guise.exe`, present, true},
		{"alias to a deleted exe", "URLRouterHTML", `C:\Old\urlrouter.exe`, gone, true},
		{"another installed browser", "FirefoxURL-1", `C:\F\firefox.exe`, present, false},
		{"foreign unparseable command", "FirefoxURL-1", "", exeDeleted, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := canRepoint(tt.pid, tt.handler, tt.deleted); got != tt.want {
				t.Errorf("canRepoint(%q, %q) = %v, want %v", tt.pid, tt.handler, got, tt.want)
			}
		})
	}
}

// TestDecideHealthMalformedOwnCommand: guise's own class with a command that
// cannot be parsed must be repaired, not handed to Default Apps, where choosing
// the same broken registration would not fix it.
func TestDecideHealthMalformedOwnCommand(t *testing.T) {
	resolve := func(string) string { return exeFromCommand(`"C:\Apps\Guise\guise.exe`) }
	if got := decideHealth(`C:\Apps\Guise\guise.exe`, "", progID, resolve, exeDeleted); got != HealthRepairable {
		t.Errorf("health = %v, want HealthRepairable", got)
	}
}

func TestExeDeleted(t *testing.T) {
	dir := t.TempDir()
	present := filepath.Join(dir, "present.exe")
	if err := os.WriteFile(present, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// A drive letter with nothing mounted, if this machine has one.
	unmounted := ""
	for c := 'Z'; c >= 'D'; c-- {
		if _, err := os.Stat(string(c) + `:\`); os.IsNotExist(err) {
			unmounted = string(c) + `:\Browser\browser.exe`
			break
		}
	}
	tests := []struct {
		name string
		path string
		want bool
	}{
		{"deleted exe", filepath.Join(dir, "gone.exe"), true},
		{"deleted install dir", filepath.Join(dir, "gone", "app.exe"), true},
		{"present exe", present, false},
		{"bare name resolved via PATH", "rundll32.exe", false},
		{"fragment of an unquoted path", filepath.Join(dir, "Program"), false},
		{"unmounted drive", unmounted, false},
		{"empty", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := exeDeleted(tt.path); got != tt.want {
				t.Errorf("exeDeleted(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestSamePath(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want bool
	}{
		{"identical", `C:\A\guise.exe`, `C:\A\guise.exe`, true},
		{"case-insensitive", `C:\A\Guise.exe`, `c:\a\guise.EXE`, true},
		{"separators and dot segments", `C:\A\.\guise.exe`, `C:\A\guise.exe`, true},
		{"different file", `C:\A\guise.exe`, `C:\A\chrome.exe`, false},
		{"empty never matches", ``, `C:\A\guise.exe`, false},
		{"both empty", ``, ``, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := samePath(tt.a, tt.b); got != tt.want {
				t.Errorf("samePath(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
			}
		})
	}
}

// TestSetAndDeleteValue exercises the registry plumbing against a throwaway key
// so it never disturbs the real browser-registration or autostart entries.
func TestSetAndDeleteValue(t *testing.T) {
	const testKey = `SOFTWARE\GuiseSelfTest`
	t.Cleanup(func() { registry.DeleteKey(registry.CURRENT_USER, testKey) })

	if err := setString(testKey, "val", "hello"); err != nil {
		t.Fatalf("setString: %v", err)
	}

	k, err := registry.OpenKey(registry.CURRENT_USER, testKey, registry.QUERY_VALUE)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	got, _, err := k.GetStringValue("val")
	k.Close()
	if err != nil || got != "hello" {
		t.Fatalf("GetStringValue = %q, %v; want hello", got, err)
	}

	if err := deleteValue(testKey, "val"); err != nil {
		t.Fatalf("deleteValue: %v", err)
	}
	// Deleting a missing value is a no-op, not an error.
	if err := deleteValue(testKey, "val"); err != nil {
		t.Errorf("deleteValue on missing value should be nil, got %v", err)
	}
}
