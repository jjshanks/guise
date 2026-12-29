//go:build windows

// Command guise is a single Windows binary with three modes (§2), selected
// by how it is invoked:
//
//	guise.exe               opened by hand — offer setup, or show the tray (§16.5).
//	guise.exe <url>         ROUTE mode  — match, launch Chrome, exit.
//	guise.exe --tray        TRAY mode   — tray icon + rule editor.
//	guise.exe --setup       SETUP mode  — register + autostart + launch tray +
//	                                      deep-link to Default Apps, then exit (§16).
//	guise.exe --register    SETUP mode  — write HKCU registry entries.
//	guise.exe --unregister  SETUP mode  — remove them.
//	guise.exe --version     report the embedded build version and exit.
//
// Every invocation is self-contained and self-routing: Windows runs this same
// exe for each clicked link, so ROUTE mode re-reads config from disk each time.
package main

// Regenerate the embedded manifest + icon resource (run `go generate`):
//go:generate rsrc -manifest guise.manifest -ico icon.ico -arch amd64 -o rsrc_windows_amd64.syso

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"

	"guise/internal/applog"
	"guise/internal/notify"
	"guise/internal/router"
	"guise/internal/setup"
	"guise/internal/tray"
	"guise/internal/version"
	"guise/internal/winreg"
	"guise/internal/winutil"
)

// main keeps no logic of its own beyond translating run's exit code: calling
// os.Exit here (rather than inside run) is what lets run's deferred log close
// actually execute before the process ends.
func main() {
	os.Exit(run())
}

// run dispatches on argv and returns the process exit code.
func run() int {
	if f, err := applog.Setup(); err != nil {
		log.Printf("logging setup failed, using default: %v", err)
	} else {
		defer f.Close()
	}

	args := os.Args[1:]
	switch {
	case len(args) == 0:
		// Opened by hand, e.g. a double-click (§16.5). Windows' registered
		// command always passes an argument, so this is never a link click.
		exe, ok := selfPath()
		if !ok {
			return 1
		}
		return setup.Launch(exe, setup.LaunchDeps{
			RegisteredExe: winreg.RegisteredExe,
			Confirm:       notify.Confirm,
			Setup:         setupDeps(),
		})
	case args[0] == "--version", args[0] == "-v":
		printVersion()
		return 0
	case args[0] == "--unregister":
		// Unregister only deletes keys, so it needs no exe path.
		return unregister()
	case args[0] == "--setup":
		exe, ok := selfPath()
		if !ok {
			return 1
		}
		return setup.Run(exe, setupDeps())
	case args[0] == "--register":
		exe, ok := selfPath()
		if !ok {
			return 1
		}
		return register(exe)
	case args[0] == "--tray":
		exe, ok := selfPath()
		if !ok {
			return 1
		}
		tray.Run(exe, len(args) > 1 && args[1] == "--after-update") // Blocks until Quit.
		return 0
	case strings.HasPrefix(args[0], "-"):
		// A URL Windows hands us always starts with a scheme, never a dash.
		// An unrecognized flag is a misinvocation; forwarding it to Chrome as a
		// "URL" would let Chrome parse it as a switch, so reject it instead.
		log.Printf("unknown flag %q (expected a URL or a mode flag)", args[0])
		return 2
	default:
		// ROUTE mode: the first argument is the URL Windows handed us (§3.1).
		// An empty one opens Chrome normally (§10).
		return routeExit(router.Route(args[0]))
	}
}

// selfPath resolves this executable's path, which --register and --tray bake
// into the registry. On failure it surfaces the problem and reports !ok: an
// empty or wrong path would silently produce a default-browser registration
// that launches nothing, so these modes must fail loudly rather than continue.
func selfPath() (string, bool) {
	exe, err := os.Executable()
	if err != nil {
		log.Printf("resolving own path: %v", err)
		notify.Error("Guise", "Could not determine the Guise executable path.\n\nSetup cannot continue.")
		return "", false
	}
	return exe, true
}

// setupDeps wires the real HKCU, tray-spawn, and shell-open boundaries into the
// pure orchestration in internal/setup (§16). The tray is
// spawned detached with Start (not Run) — the same pattern the updater uses to
// relaunch — so it outlives this short-lived --setup process.
func setupDeps() setup.Deps {
	return setup.Deps{
		Register:            winreg.Register,
		RepairStaleDefaults: winreg.RepairStaleDefaults,
		SetAutostart:        winreg.SetAutostart,
		IsDefault:           winreg.IsDefault,
		TrayRunning:         tray.IsRunning,
		SpawnTray:           func(exe string) error { return exec.Command(exe, "--tray").Start() },
		OpenSettings:        winutil.ShellOpen,
		Notify:              notify.Info,
	}
}

func register(exe string) int {
	if err := winreg.Register(exe); err != nil {
		log.Printf("register: %v", err)
		notify.Error("Guise", "Registration failed:\n"+err.Error())
		return 1
	}
	log.Printf("registered exe=%q", exe)

	// Re-point any stale ProgIDs from earlier installs at this exe so a
	// UserChoiceLatest still naming them doesn't dead-end clicks (#8, §3.3).
	if repaired := winreg.RepairStaleDefaults(exe); len(repaired) > 0 {
		log.Printf("repaired stale ProgIDs: %v", repaired)
	}

	msg := "Guise is now registered as an available browser.\n\n"
	if isDef, _ := winreg.IsDefault(exe); isDef {
		msg += "It is already your default browser."
	} else {
		// Windows 11 forbids silent default changes (§3.3); guide the user.
		msg += "To finish, set it as your default in:\nSettings → Apps → Default apps → Guise → Set default."
	}
	notify.Info("Guise", msg)
	return 0
}

func unregister() int {
	if err := winreg.Unregister(); err != nil {
		log.Printf("unregister: %v", err)
		notify.Error("Guise", "Unregister failed:\n"+err.Error())
		return 1
	}
	log.Printf("unregistered")
	notify.Info("Guise", "Guise has been unregistered.")
	return 0
}

// printVersion reports the build version (§8). When launched from a terminal it
// prints one line to that console; when launched without one (e.g.
// double-clicked) it falls back to a dialog. Unlike --register/--unregister it
// must not block on a modal in the common scripted case, so the console path is
// preferred.
func printVersion() {
	s := version.String()
	if con := attachParentConsole(); con != nil {
		fmt.Fprintln(con, s)
		_ = con.Close()
		return
	}
	notify.Info("Guise", s)
}

// routeExit maps a routing error to a non-zero exit code for scripted use,
// without printing (the windowsgui binary has no console).
func routeExit(err error) int {
	if err != nil {
		return 1
	}
	return 0
}
