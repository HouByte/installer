package platform

import (
	"path/filepath"
	"testing"
)

func TestExpandPath(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "home", "tester")
	env := map[string]string{"APPDATA": filepath.Join(home, "AppData", "Roaming")}
	getenv := func(key string) string { return env[key] }

	cases := []struct {
		input string
		want  string
	}{
		{"~/Applications/App", filepath.Join(home, "Applications", "App")},
		{"${APPDATA}/App", filepath.Join(home, "AppData", "Roaming", "App")},
		{"${MISSING:-/opt/app}", "/opt/app"},
	}
	for _, tc := range cases {
		got, err := ExpandPath(tc.input, home, getenv)
		if err != nil {
			t.Fatalf("ExpandPath(%q): %v", tc.input, err)
		}
		if got != tc.want {
			t.Fatalf("ExpandPath(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
	if _, err := ExpandPath("${MISSING}/app", home, getenv); err == nil {
		t.Fatal("expected missing environment variable to fail")
	}
	if _, err := ExpandPath("relative/path", home, getenv); err == nil {
		t.Fatal("expected relative path to fail")
	}
}

func TestStateRoot(t *testing.T) {
	home := filepath.Join(string(filepath.Separator), "home", "tester")
	env := map[string]string{
		"LOCALAPPDATA":   filepath.Join(home, "AppData", "Local"),
		"XDG_STATE_HOME": filepath.Join(home, "state"),
	}
	getenv := func(key string) string { return env[key] }
	cases := map[string]string{
		"darwin":  filepath.Join(home, "Library", "Application Support", "installer", "state", "demo"),
		"windows": filepath.Join(home, "AppData", "Local", "installer", "state", "demo"),
		"linux":   filepath.Join(home, "state", "installer", "demo"),
	}
	for goos, want := range cases {
		got, err := StateRoot("demo", goos, home, getenv)
		if err != nil {
			t.Fatalf("StateRoot(%s): %v", goos, err)
		}
		if got != want {
			t.Fatalf("StateRoot(%s) = %q, want %q", goos, got, want)
		}
	}
}
