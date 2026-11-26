package config

import (
	"os"
	"testing"
)

func TestEnsureHomeTightensAnExistingHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MICROWAVE_HOME", home)
	if err := os.Chmod(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := EnsureHome(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(home)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("home mode %v err %v, want 0700", info.Mode().Perm(), err)
	}
}

func TestEnsureHomeCreatesIt(t *testing.T) {
	home := t.TempDir() + "/nested/home"
	t.Setenv("MICROWAVE_HOME", home)
	if err := EnsureHome(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(home); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("home mode %v err %v, want 0700", info.Mode().Perm(), err)
	}
}
