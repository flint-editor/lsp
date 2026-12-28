package main

import (
	"bytes"
	"os"
	"path/filepath"
)

// installRoot is where installs go: flint's home's folder of them (~/.flint/servers, which flint names in
// FLINT_SERVERS: shared by every project, kept when the extension is installed again), or with an older
// flint the state folder's servers.
func installRoot(state string) string {
	if d := os.Getenv("FLINT_SERVERS"); d != "" {
		return d
	}
	return filepath.Join(state, "servers")
}

// moveToShared moves what an earlier version installed in the state folder into installRoot, once:
// each NAME folder that is not there yet, then the paths lsp.ini and the moved scripts name.
func moveToShared(state string) {
	old, root := filepath.Join(state, "servers"), installRoot(state)
	if root == old {
		return
	}
	entries, err := os.ReadDir(old)
	if err != nil || len(entries) == 0 {
		return
	}
	from, to := []byte(old+string(filepath.Separator)), []byte(root+string(filepath.Separator))
	moved := false
	for _, e := range entries {
		src, dst := filepath.Join(old, e.Name()), filepath.Join(root, e.Name())
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		if os.MkdirAll(root, 0700) != nil || os.Rename(src, dst) != nil {
			continue
		}
		moved = true
		// a Python environment's programs start with "#!OLD/…/python": they name the new place now
		filepath.Walk(dst, func(path string, info os.FileInfo, err error) error {
			if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 || filepath.Base(filepath.Dir(path)) != "bin" {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil || !bytes.HasPrefix(data, []byte("#!")) || !bytes.Contains(data, from) {
				return nil
			}
			os.WriteFile(path, bytes.ReplaceAll(data, from, to), info.Mode().Perm())
			return nil
		})
	}
	if !moved {
		return
	}
	record := filepath.Join(state, "lsp.ini")
	if data, err := os.ReadFile(record); err == nil && bytes.Contains(data, from) {
		os.WriteFile(record, bytes.ReplaceAll(data, from, to), 0600)
	}
	if rest, _ := os.ReadDir(old); len(rest) == 0 {
		os.Remove(old)
	}
}
