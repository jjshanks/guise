package setup

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

const (
	thisExe      = `C:\Users\me\Downloads\guise.exe`
	installedExe = `C:\Programs\Guise\guise.exe`
)

func TestLaunch(t *testing.T) {
	tests := []struct {
		name       string
		registered string
		accept     bool
		running    bool
		spawnErr   error

		wantCode    int
		wantConfirm bool
		wantSetup   bool
		wantSpawned string // exe the tray was started from; "" = not started
		wantNotice  string
	}{
		{name: "unregistered, accepted", accept: true,
			wantConfirm: true, wantSetup: true, wantSpawned: thisExe, wantNotice: "registered and running"},
		{name: "unregistered, declined", wantConfirm: true},
		{name: "registered, tray stopped", registered: installedExe,
			wantSpawned: installedExe, wantNotice: "system tray"},
		{name: "registered, tray running", registered: installedExe, running: true,
			wantNotice: "system tray"},
		{name: "registered, tray fails", registered: installedExe, spawnErr: errors.New("boom"),
			wantCode: 1, wantSpawned: installedExe, wantNotice: "boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeDeps{trayRunning: tt.running}
			d := f.deps()
			spawned := ""
			d.SpawnTray = func(exe string) error {
				spawned = exe
				return tt.spawnErr
			}
			question := ""
			code := Launch(thisExe, LaunchDeps{
				RegisteredExe: func() string { return tt.registered },
				Confirm: func(_, message string) bool {
					question = message
					return tt.accept
				},
				Setup: d,
			})

			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			if got := question != ""; got != tt.wantConfirm {
				t.Errorf("asked = %v, want %v", got, tt.wantConfirm)
			}
			if tt.wantConfirm && !strings.Contains(question, thisExe) {
				t.Errorf("question does not name the exe location: %q", question)
			}
			if got := slices.Contains(f.calls, "register"); got != tt.wantSetup {
				t.Errorf("registered = %v, want %v", got, tt.wantSetup)
			}
			if spawned != tt.wantSpawned {
				t.Errorf("tray started from %q, want %q", spawned, tt.wantSpawned)
			}
			notices := strings.Join(f.notifications, "\n")
			if tt.wantNotice == "" && notices != "" {
				t.Errorf("unexpected notice %q", notices)
			}
			if !strings.Contains(notices, tt.wantNotice) {
				t.Errorf("notice = %q, want it to contain %q", notices, tt.wantNotice)
			}
		})
	}
}
