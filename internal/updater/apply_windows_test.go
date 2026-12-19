package updater

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRelaunchFailureRestoresExecutableAndDownload(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "guise.exe")
	files := map[string]string{exe: "original", exe + ".new": "replacement"}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	failure := errors.New("launch failed")
	err := apply(exe, exe+".new", func(string) error { return failure })
	if !errors.Is(err, failure) {
		t.Fatalf("apply: %v", err)
	}
	for path, want := range files {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Errorf("%s: got %q, %v; want %q", path, got, err, want)
		}
	}
}

func TestFailedRollbackKeepsRegisteredPath(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "guise.exe")
	for path, content := range map[string]string{exe: "original", exe + ".new": "replacement"} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	failure := errors.New("launch failed")
	err := apply(exe, exe+".new", func(string) error {
		// Make the original unavailable before rollback.
		if err := os.Rename(oldPath(exe), exe+".backup"); err != nil {
			t.Fatal(err)
		}
		return failure
	})
	if !errors.Is(err, failure) {
		t.Fatalf("apply: %v", err)
	}
	if got, err := os.ReadFile(exe); err != nil || string(got) != "replacement" {
		t.Fatalf("registered path contains %q, %v", got, err)
	}
}
