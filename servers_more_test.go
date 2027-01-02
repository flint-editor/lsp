package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestNewerVersion(t *testing.T) {
	cases := []struct {
		installed, latest string
		want              bool
	}{
		{"v0.17.1", "v0.25.0", true},
		{"v0.25.0", "v0.25.0", false},
		{"v0.26.0", "v0.25.0", false},
		{"0.0.1-alpha.30", "1.4.0", true},
		{"1.2.0-alpha", "1.2.0", true},
		{"2024-11-26", "2026-12-14", true},
		{"2026-12-13", "2026-12-14", false}, // built the day before its tag
		{"2026-12-11", "2026-12-14", true},
		{"2026-12-14", "2026-12-14", false},
		{"1.83.0", "2026-12-14", false}, // different kinds: no claim
		{"", "1.0", false},
		{"v0.17.1", "gopls/v0.18.0", true},
	}
	for _, c := range cases {
		if got := newerVersion(c.installed, c.latest); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v", c.installed, c.latest, got)
		}
	}
}

func TestInstalledHere(t *testing.T) {
	if v := installedHere("/s", "/s/servers/rust-analyzer/2026-12-14/rust-analyzer"); v != "2026-12-14" {
		t.Fatal(v)
	}
	if v := installedHere("/s", "/s/servers/lua/3.19.4/libexec/bin/lua-language-server"); v != "3.19.4" {
		t.Fatal(v)
	}
	if v := installedHere("/s", "/usr/bin/clangd"); v != "" {
		t.Fatal(v)
	}
}

func TestDisplayVersion(t *testing.T) {
	if v := displayVersion("rust-analyzer 1.83.0 (90b35a6 2024-11-26)", "2026-12-14"); v != "2024-11-26" {
		t.Errorf("date style: %q", v)
	}
	if v := displayVersion("golang.org/x/tools/gopls v0.17.1", "v0.25.0"); v != "v0.17.1" {
		t.Errorf("gopls: %q", v)
	}
	if v := displayVersion("ty 0.0.1-alpha.30 (abc 2025-06-01)", "1.4.0"); v != "0.0.1-alpha.30" {
		t.Errorf("ty: %q", v)
	}
}

func TestParsePurl(t *testing.T) {
	p, ok := parsePurl("pkg:npm/%40vtsls/language-server@0.2.9")
	if !ok || p.kind != "npm" || p.path != "@vtsls/language-server" || p.version != "0.2.9" {
		t.Fatalf("%+v %v", p, ok)
	}
	p, ok = parsePurl("pkg:golang/golang.org/x/tools/gopls@v0.25.0")
	if !ok || p.path != "golang.org/x/tools/gopls" || p.version != "v0.25.0" {
		t.Fatalf("%+v", p)
	}
	p, ok = parsePurl("pkg:pypi/python-lsp-server@1.12.0?extra=all#all")
	if !ok || p.qualifiers != "extra=all" || p.subpath != "all" {
		t.Fatalf("%+v", p)
	}
	if _, ok := parsePurl("npm/x@1"); ok {
		t.Fatal("no pkg: prefix")
	}
}

func pkgFrom(t *testing.T, js string) *masonPackage {
	var p masonPackage
	if err := json.Unmarshal([]byte(js), &p); err != nil {
		t.Fatal(err)
	}
	return &p
}

func TestPlanInstall(t *testing.T) {
	state := t.TempDir()
	gopls := pkgFrom(t, `{"name":"gopls","source":{"id":"pkg:golang/golang.org/x/tools/gopls@v0.25.0"},"bin":{"gopls":"golang:gopls"}}`)
	pl, err := planInstall(state, gopls, "gopls")
	if err != nil || strings.Join(pl.command, " ") != "go install golang.org/x/tools/gopls@v0.25.0" ||
		pl.env[0] != "GOBIN="+filepath.Join(state, "servers/gopls/v0.25.0/bin") {
		t.Fatalf("%+v %v", pl, err)
	}
	tsls := pkgFrom(t, `{"name":"typescript-language-server","source":{"id":"pkg:npm/typescript-language-server@6.1.0","extra_packages":["typescript@6.0.3"]},"bin":{"typescript-language-server":"npm:typescript-language-server"}}`)
	pl, err = planInstall(state, tsls, "typescript-language-server")
	if err != nil || !strings.HasSuffix(strings.Join(pl.command, " "), "typescript-language-server@6.1.0 typescript@6.0.3") ||
		pl.binRel != filepath.Join("node_modules", ".bin", "typescript-language-server") {
		t.Fatalf("%+v %v", pl, err)
	}
	if runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" {
		clangd := pkgFrom(t, `{"name":"clangd","source":{"id":"pkg:github/clangd/clangd@23.1.0","asset":[{"target":["darwin_x64","darwin_arm64"],"file":"clangd-mac-{{version}}.zip","bin":"clangd_{{version}}/bin/clangd"}]},"bin":{"clangd":"{{source.asset.bin}}"}}`)
		pl, err = planInstall(state, clangd, "clangd")
		if err != nil || pl.url != "https://github.com/clangd/clangd/releases/download/23.1.0/clangd-mac-23.1.0.zip" || pl.binRel != "clangd_23.1.0/bin/clangd" {
			t.Fatalf("%+v %v", pl, err)
		}
		ra := pkgFrom(t, `{"name":"rust-analyzer","source":{"id":"pkg:github/rust-lang/rust-analyzer@2026-12-14","asset":[{"target":"darwin_arm64","file":"rust-analyzer-aarch64-apple-darwin.gz","bin":"rust-analyzer-aarch64-apple-darwin"}]},"bin":{"rust-analyzer":"{{source.asset.bin}}"}}`)
		pl, err = planInstall(state, ra, "rust-analyzer")
		if err != nil || pl.binRel != "rust-analyzer" {
			t.Fatalf("%+v %v", pl, err)
		}
	}
	if _, err := planInstall(state, gopls, "other"); err == nil {
		t.Fatal("a program the package does not install")
	}
}

func TestUnpack(t *testing.T) {
	dir := t.TempDir()
	var tgz bytes.Buffer
	gz := gzip.NewWriter(&tgz)
	tw := tar.NewWriter(gz)
	body := []byte("#!/bin/sh\necho hi\n")
	tw.WriteHeader(&tar.Header{Name: "pkg/bin/srv", Mode: 0755, Size: int64(len(body)), Typeflag: tar.TypeReg})
	tw.Write(body)
	tw.WriteHeader(&tar.Header{Name: "pkg/bin/alias", Linkname: "srv", Typeflag: tar.TypeSymlink})
	tw.Close()
	gz.Close()
	if err := unpack(tgz.Bytes(), "x.tar.gz", dir, "srv"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "pkg/bin/alias")); string(b) != string(body) {
		t.Fatalf("link: %q", b)
	}
	var bad bytes.Buffer
	zw := zip.NewWriter(&bad)
	w, _ := zw.Create("../escape")
	w.Write([]byte("x"))
	zw.Close()
	if err := unpack(bad.Bytes(), "x.zip", dir, "srv"); err == nil {
		t.Fatal("an entry leaving the folder")
	}
	var one bytes.Buffer
	gz = gzip.NewWriter(&one)
	gz.Write(body)
	gz.Close()
	if err := unpack(one.Bytes(), "srv-aarch64.gz", dir, "srv"); err != nil {
		t.Fatal(err)
	}
	// Windows has no executable bit
	if st, err := os.Stat(filepath.Join(dir, "srv")); err != nil || (runtime.GOOS != "windows" && st.Mode()&0100 == 0) {
		t.Fatalf("gz: %v %v", st, err)
	}
	if err := unpack(nil, "x.tar.xz", dir, "srv"); err == nil {
		t.Fatal("xz is not supported")
	}
}

func TestEditServers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lsp.ini")
	os.WriteFile(path, []byte("# mine\n[servers]\nGo = gopls\nC = off\n# keep\n"), 0600)
	if err := editServers(path, map[string]string{"C": "", "Python": "ty server", "Go": "/x/gopls"}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if want := "# mine\n[servers]\nGo = /x/gopls\nPython = ty server\n# keep\n"; string(got) != want {
		t.Fatalf("%q", got)
	}
	fresh := filepath.Join(t.TempDir(), "lsp.ini")
	if err := editServers(fresh, map[string]string{"Rust": "off"}); err != nil {
		t.Fatal(err)
	}
	if cfg, err := readConfig(fresh); err != nil || cfg["Rust"] == nil || len(cfg["Rust"]) != 0 {
		t.Fatalf("%v %v", cfg, err)
	}
	if v := commandValue([]string{"/a b/srv", "--stdio"}); v != `["/a b/srv","--stdio"]` {
		t.Fatal(v)
	}
}

func TestFoundRows(t *testing.T) {
	config := map[string][]string{"C": {}}
	rows, metas := foundRows(config, map[string]bool{"ty": true}, map[string]bool{"ruff": true}, fakeLook("ty", "pylsp", "ruff", "vtsls", "ccls"))
	var names []string
	for _, r := range rows {
		names = append(names, r.name+":"+r.langs)
	}
	if strings.Join(names, " ") != "ccls:C++ vtsls:JavaScript, TypeScript pylsp:Python" {
		t.Fatalf("%v", names)
	}
	if !metas[0].found || metas[1].argv[1] != "--stdio" {
		t.Fatalf("%+v", metas)
	}
}

func registryZip(t *testing.T, version string) []byte {
	var z bytes.Buffer
	zw := zip.NewWriter(&z)
	w, _ := zw.Create("registry.json")
	w.Write([]byte(`[{"name":"gopls","categories":["LSP"],"source":{"id":"pkg:golang/golang.org/x/tools/gopls@` + version + `"},"bin":{"gopls":"golang:gopls"}}]`))
	zw.Close()
	return z.Bytes()
}

func sha(b []byte) string {
	s := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(s[:])
}

// a registry whose releases are: today's (too new), a draft a week old, then one 8 days old on the
// second page; digest "bad" gives that one a wrong digest
func fakeRegistry(t *testing.T, digest string) *httptest.Server {
	fresh, settled := registryZip(t, "v0.99.0"), registryZip(t, "v0.25.0")
	if digest == "" {
		digest = sha(settled)
	}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := func(tag string, age time.Duration, draft bool, file, dig string) map[string]any {
			return map[string]any{"tag_name": tag, "draft": draft, "published_at": time.Now().Add(-age).Format(time.RFC3339),
				"assets": []map[string]any{{"name": "registry.json.zip", "browser_download_url": srv.URL + "/" + file, "digest": dig}}}
		}
		switch {
		case r.URL.Path == "/releases" && r.URL.Query().Get("page") == "1":
			page := []map[string]any{rel("today", time.Hour, false, "fresh", sha(fresh)), rel("draft", 8*24*time.Hour, true, "fresh", sha(fresh))}
			for len(page) < 100 {
				page = append(page, rel("recent", 2*24*time.Hour, false, "fresh", sha(fresh)))
			}
			json.NewEncoder(w).Encode(page)
		case r.URL.Path == "/releases":
			json.NewEncoder(w).Encode([]map[string]any{rel("settled", 8*24*time.Hour, false, "settled", digest)})
		case r.URL.Path == "/fresh":
			w.Write(fresh)
		case r.URL.Path == "/settled":
			w.Write(settled)
		default:
			http.NotFound(w, r)
		}
	}))
	return srv
}

func TestRegistryTakesTheNewestReleaseAWeekOld(t *testing.T) {
	srv := fakeRegistry(t, "")
	defer srv.Close()
	state := t.TempDir()
	r := &registry{}
	if err := r.fetch(state, srv.Client(), srv.URL+"/releases"); err != nil {
		t.Fatal(err)
	}
	if p := r.forProgram("/home/me/go/bin/gopls"); p == nil || p.version() != "v0.25.0" || p.sourceText() != "golang.org/x/tools/gopls · go install" {
		t.Fatalf("%+v", p)
	}
	if b, _ := os.ReadFile(filepath.Join(state, registryFile+".release")); !strings.HasPrefix(string(b), "settled\n") {
		t.Fatalf("%q", b)
	}
	again := &registry{}
	if !again.load(state) || again.named("gopls") == nil {
		t.Fatal("the kept copy")
	}
}

func TestRegistryWithAWrongDigestIsRefused(t *testing.T) {
	srv := fakeRegistry(t, "sha256:"+strings.Repeat("0", 64))
	defer srv.Close()
	r := &registry{}
	if err := r.fetch(t.TempDir(), srv.Client(), srv.URL+"/releases"); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("%v", err)
	}
	if checkDigest([]byte("x"), "") == nil {
		t.Fatal("no digest is refused for the registry")
	}
}

func TestInstallsHoldDependenciesToTheWeek(t *testing.T) {
	state := t.TempDir()
	npmPkg := pkgFrom(t, `{"name":"bash-language-server","source":{"id":"pkg:npm/bash-language-server@5.4.3"},"bin":{"bash-language-server":"npm:bash-language-server"}}`)
	pl, err := planInstall(state, npmPkg, "bash-language-server")
	if err != nil {
		t.Fatal(err)
	}
	before := "--before=" + pl.cutoff.UTC().Format(time.RFC3339)
	if !strings.Contains(strings.Join(pl.command, " "), before) || time.Since(pl.cutoff) < releaseDelay-time.Minute {
		t.Fatalf("%v", pl.command)
	}
	cargoPkg := pkgFrom(t, `{"name":"taplo","source":{"id":"pkg:cargo/taplo-cli@0.9.3"},"bin":{"taplo":"cargo:taplo"}}`)
	if pl, err = planInstall(state, cargoPkg, "taplo"); err != nil || pl.command[2] != "--locked" {
		t.Fatalf("%v %v", pl, err)
	}
}

func TestReleaseFileDigestIsChecked(t *testing.T) {
	body := []byte("#!/bin/sh\n")
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	zw.Write(body)
	zw.Close()
	digest := sha(gz.Bytes())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/o/r/releases/tags/1.0":
			json.NewEncoder(w).Encode(map[string]any{"tag_name": "1.0", "assets": []map[string]any{{"name": "srv.gz", "digest": digest}}})
		case "/file":
			w.Write(gz.Bytes())
		}
	}))
	defer srv.Close()
	old := githubAPI
	githubAPI = srv.URL
	defer func() { githubAPI = old }()
	plan := func() *installPlan {
		return &installPlan{pkg: pkgFrom(t, `{"name":"srv","source":{"id":"pkg:github/o/r@1.0"}}`), program: "srv",
			version: "1.0", dir: t.TempDir(), url: srv.URL + "/file", file: "srv.gz", binRel: "srv", ghRepo: "o/r"}
	}
	if _, err := plan().run(context.Background(), srv.Client()); err != nil {
		t.Fatal(err)
	}
	digest = "sha256:" + strings.Repeat("1", 64)
	if _, err := plan().run(context.Background(), srv.Client()); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("a wrong digest: %v", err)
	}
}

func TestCatalog(t *testing.T) {
	var pkgs []masonPackage
	json.Unmarshal([]byte(`[
	 {"name":"gopls","categories":["LSP"],"languages":["Go"],"source":{"id":"pkg:golang/golang.org/x/tools/gopls@v0.25.0"},"bin":{"gopls":"golang:gopls"}},
	 {"name":"basedpyright","categories":["LSP"],"languages":["Python"],"source":{"id":"pkg:pypi/basedpyright@1.30.0"},"bin":{"basedpyright":"pypi:basedpyright","basedpyright-langserver":"pypi:basedpyright-langserver"}},
	 {"name":"marksman","categories":["LSP"],"languages":["Markdown"],"source":{"id":"pkg:github/artempyanykh/marksman@2026-02-08"},"bin":{"marksman":"x"}},
	 {"name":"nosuchls","categories":["LSP"],"languages":["Python"],"source":{"id":"pkg:npm/nosuchls@0.0.80"},"bin":{"nosuchls":"npm:nosuchls"}},
	 {"name":"tsc","categories":["LSP"],"languages":["TypeScript","JavaScript"],"source":{"id":"pkg:npm/typescript@7.1.2"},"bin":{"tsc":"npm:tsc"}},
	 {"name":"prettier","categories":["Formatter"],"languages":["Go"],"source":{"id":"pkg:npm/prettier@3.0.0"},"bin":{"prettier":"npm:prettier"}}]`), &pkgs)
	got := buildCatalog(t.TempDir(), pkgs, map[string]bool{"gopls": true})
	var lines []string
	for _, e := range got {
		lines = append(lines, e.name+" "+e.state+" "+e.langs+" "+e.note)
	}
	want := []string{
		"basedpyright available Python ",
		"gopls installed Go ",
		"nosuchls unsupported Python flint does not know how to start nosuchls yet",
		"tsc available JavaScript, TypeScript ",
	}
	if strings.Join(lines, "|") != strings.Join(want, "|") {
		t.Fatalf("%q", lines)
	}
	body := encodeCatalog("mason-registry x", got[:1])
	if !strings.HasPrefix(string(body), "1 16\nmason-registry xavailable 12 ") {
		t.Fatalf("%q", body)
	}
	l := &lsp{reg: &registry{}}
	l.reg.set(pkgs, time.Now())
	m, ok := l.catalogMeta("basedpyright")
	if !ok || m.program != "basedpyright-langserver" || strings.Join(m.argv, " ") != "basedpyright-langserver --stdio" || m.pkgName != "basedpyright" {
		t.Fatalf("%+v %v", m, ok)
	}
	// a server that is neither a default nor an alternative starts as servers_commands.go says
	m, ok = l.catalogMeta("tsc")
	if !ok || strings.Join(m.argv, " ") != "tsc --lsp --stdio" || strings.Join(m.langs, ",") != "JavaScript,TypeScript" {
		t.Fatalf("%+v %v", m, ok)
	}
}
