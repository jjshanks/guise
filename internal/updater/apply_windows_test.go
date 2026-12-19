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
