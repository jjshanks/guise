package tray

import (
	"testing"
	"testing/synctest"
)

func TestTrayHandoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		attempts := 0
		acquire := func() (func(), bool) {
			attempts++
			if attempts < 3 {
				return nil, false
			}
			return func() {}, true
		}
		if _, ok := acquireTray(false, acquire); ok || attempts != 1 {
			t.Fatal("ordinary duplicate retried")
		}
		if _, ok := acquireTray(true, acquire); !ok || attempts != 3 {
			t.Fatal("replacement failed to acquire after shutdown")
		}
		if _, ok := acquireTray(true, func() (func(), bool) { return nil, false }); ok {
			t.Fatal("replacement bypassed singleton")
		}
	})
}
