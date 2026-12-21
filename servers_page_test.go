package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func fakeLook(found ...string) func(string) (string, error) {
	return func(p string) (string, error) {
		for _, f := range found {
			if f == p {
				return "/bin/" + p, nil
			}
		}
		return "", errors.New("not found")
	}
}

func TestServerRowsGroupAndState(t *testing.T) {
	defaults := map[string][]string{
		"Go": {"gopls"}, "TypeScript": {"tsls", "--stdio"}, "JavaScript": {"tsls", "--stdio"},
		"Rust": {"rust-analyzer"}, "C": {"clangd"}, "Zig": {"zls"},
	}
	config := map[string][]string{"Python": {"ty", "server"}, "C": {}, "Zig": {"zls"}}
	live := map[string]liveServer{
		"Go":         {started: true, ready: true},
		"TypeScript": {started: true, ended: true, reason: "tsls exited with status 1"},
		"Python":     {started: true},
	}
	rows, _ := buildServerRows(config, defaults, live, fakeLook("gopls", "tsls", "ty", "rust-analyzer"))
	got := map[string]serverRow{}
	for _, r := range rows {
		got[r.id] = r
	}
	want := map[string]serverRow{
		"clangd":        {state: "off", id: "clangd", langs: "C", name: "clangd", source: "lsp.ini"},
		"gopls":         {state: "running", id: "gopls", langs: "Go", name: "gopls", path: "/bin/gopls"},
		"tsls":          {state: "failed", id: "tsls", langs: "JavaScript, TypeScript", name: "tsls", path: "/bin/tsls --stdio", errorT: "tsls exited with status 1"},
		"ty":            {state: "starting", id: "ty", langs: "Python", name: "ty", source: "lsp.ini", path: "/bin/ty server"},
		"rust-analyzer": {state: "idle", id: "rust-analyzer", langs: "Rust", name: "rust-analyzer", path: "/bin/rust-analyzer"},
		"zls":           {state: "missing", id: "zls", langs: "Zig", name: "zls", source: "lsp.ini", errorT: "zls is not on the PATH"},
	}
	if len(got) != len(want) {
		t.Fatalf("rows %+v", rows)
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: got %+v want %+v", id, got[id], w)
		}
	}
}

func TestServerRowsUniqueIDs(t *testing.T) {
	config := map[string][]string{"A": {"srv", "--a"}, "B": {"srv", "--b"}}
	rows, _ := buildServerRows(config, nil, nil, fakeLook("srv"))
	if len(rows) != 2 || rows[0].id != "srv" || rows[1].id != "srv-2" {
		t.Fatalf("%+v", rows)
	}
}

func TestEncodeServerRows(t *testing.T) {
	body := encodeServerRows([]serverRow{{state: "idle", id: "g", langs: "Go", name: "gopls", errorT: "a\nb"}}, false)
	want := "1\nidle 1 2 5 0 0 0 0 3\ngGogoplsa b"
	if string(body) != want {
		t.Fatalf("%q", body)
	}
}

func TestEncodeServerRowsWithProcesses(t *testing.T) {
	body := encodeServerRows([]serverRow{{state: "running", id: "g", name: "gopls", pid: 4242, log: "/s/logs/g.log"},
		{state: "off", id: "t", name: "tsls"}}, true)
	want := "2\nrunning 1 0 5 0 0 0 0 0 4242 13 0\nggopls/s/logs/g.logoff 1 0 4 0 0 0 0 0 0 0 0\nttsls"
	if string(body) != want {
		t.Fatalf("%q", body)
	}
}

func TestRowsNameTheProcessAndLog(t *testing.T) {
	defaults := map[string][]string{"Go": {"srv"}, "Rust": {"rsrv"}}
	live := map[string]liveServer{
		"Go":   {started: true, ready: true, pid: 77, log: "/l/go.log"},
		"Rust": {started: true, ended: true, reason: "crashed", log: "/l/rust.log"},
	}
	rows, _ := buildServerRows(nil, defaults, live, fakeLook("srv", "rsrv"))
	if len(rows) != 2 || rows[0].pid != 77 || rows[0].log != "/l/go.log" || rows[1].state != "failed" ||
		rows[1].pid != 0 || rows[1].log != "/l/rust.log" {
		t.Fatalf("%+v", rows)
	}
}

func TestServerLogPath(t *testing.T) {
	a := serverLogPath("/st", "/p/one", "/usr/bin/gopls", "Go")
	b := serverLogPath("/st", "/p/two", "/usr/bin/gopls", "Go")
	if a == b || !strings.HasPrefix(a, filepath.Join("/st", "logs", "gopls-go-")) || !strings.HasSuffix(a, ".log") {
		t.Fatalf("%s %s", a, b)
	}
}
