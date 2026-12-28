package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestInstallsMoveToFlintsHomeOnce(t *testing.T) {
	state, root := t.TempDir(), filepath.Join(t.TempDir(), "servers")
	old := filepath.Join(state, "servers", "thing", "1.0", "venv", "bin")
	os.MkdirAll(old, 0700)
	os.WriteFile(filepath.Join(old, "thing"), []byte("#!"+filepath.Join(old, "python")+"\nprint(1)\n"), 0755)
	record := filepath.Join(state, "lsp.ini")
	os.WriteFile(record, []byte("thing = "+filepath.Join(old, "thing")+"\n"), 0600)
	if installRoot(state) != filepath.Join(state, "servers") {
		t.Fatal("an older flint: the state folder")
	}
	moveToShared(state) // nothing to do without the folder
	t.Setenv("FLINT_SERVERS", root)
	moveToShared(state)
	now := filepath.Join(root, "thing", "1.0", "venv", "bin", "thing")
	data, err := os.ReadFile(now)
	if err != nil || !strings.HasPrefix(string(data), "#!"+filepath.Join(root, "thing", "1.0", "venv", "bin", "python")+"\n") {
		t.Fatalf("%v %q", err, data)
	}
	if st, _ := os.Stat(now); runtime.GOOS != "windows" && st.Mode().Perm() != 0755 {
		t.Fatal("not a program any more")
	}
	if rec, _ := os.ReadFile(record); string(rec) != "thing = "+now+"\n" {
		t.Fatalf("%q", rec)
	}
	if _, err := os.Stat(filepath.Join(state, "servers")); err == nil {
		t.Fatal("the old folder stays")
	}
	moveToShared(state) // again: nothing to do
}
