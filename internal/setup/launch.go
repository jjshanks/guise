package setup

import "log"

const (
	confirmSetup = "Guise isn't set up yet. Set it up now?\n\n" +
		"This registers Guise as a browser, starts it at login, and opens " +
		"Default Apps. Guise will keep running from:\n\n"
	confirmSetupTail = "\n\nTo keep it somewhere else, choose No, move the file, and open it again."

	trayHint = "Guise is running in the system tray.\n\n" +
		"If you don't see its icon, click the ^ arrow near the clock."
)

// LaunchDeps are the side-effecting boundaries of Launch.
type LaunchDeps struct {
	// RegisteredExe returns the exe that currently handles Guise links, or ""
	// if there is none or it is gone (winreg.RegisteredExe).
	RegisteredExe func() string
	// Confirm asks a Yes/No question (notify.Confirm).
	Confirm func(title, message string) bool
	// Setup is what Run needs if the user agrees to set Guise up. Launch also
	// uses its TrayRunning, SpawnTray, and Notify.
	Setup Deps
}

// Launch handles guise.exe opened with no arguments, e.g. by double-click
// (§16.5), and returns the process exit code. An unregistered Guise offers
// setup; a registered one makes sure the tray is running and says where it is.
//
// The tray is started from the registered exe, not this one, so opening a stray
// download never moves an existing install.
func Launch(exe string, d LaunchDeps) int {
	registered := d.RegisteredExe()
	if registered == "" {
		if !d.Confirm(appName, confirmSetup+exe+confirmSetupTail) {
			log.Printf("launch: not registered; setup declined")
			return 0
		}
		return Run(exe, d.Setup)
	}

	if d.Setup.TrayRunning() {
		log.Printf("launch: tray already running")
	} else if err := d.Setup.SpawnTray(registered); err != nil {
		log.Printf("launch: spawn tray exe=%q failed: %v", registered, err)
		d.Setup.Notify(appName, "The tray could not start. "+err.Error())
		return 1
	} else {
		log.Printf("launch: spawned tray exe=%q", registered)
	}
	d.Setup.Notify(appName, trayHint)
	return 0
}
