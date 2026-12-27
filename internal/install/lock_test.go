package install

import (
	"errors"
	"testing"
)

func TestStateLockRejectsConcurrentLifecycleOperation(t *testing.T) {
	root := t.TempDir()
	engine := newTestEngine(t, installTestManifest(t, root), root)
	lock, err := engine.acquireStateLock()
	if err != nil {
		t.Fatalf("acquire first lock: %v", err)
	}
	second, err := newTestEngine(t, engine.Manifest, root).acquireStateLock()
	if !errors.Is(err, ErrStateLocked) {
		t.Fatalf("second lock error = %v, want ErrStateLocked", err)
	}
	if second != nil {
		t.Fatal("second lock unexpectedly acquired")
	}
	if err := lock.release(); err != nil {
		t.Fatalf("release first lock: %v", err)
	}
	third, err := engine.Status()
	if !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("status after lock release = %v, want ErrNotInstalled", err)
	}
	if third != nil {
		t.Fatalf("unexpected status: %+v", third)
	}
}
