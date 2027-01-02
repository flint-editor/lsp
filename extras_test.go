package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flint-editor/extension-protocol/go/flintext"
)

// addFakeExtra runs a fake server beside the harness's Go server, with the document open on it
func addFakeExtra(t *testing.T, h *harness, caps string,
	handle func(f *fakeLSP, method string, id, params json.RawMessage) (any, bool)) (*server, *fakeLSP) {
	t.Helper()
	s, srv := addFakeServer(t, h.l, "Lint", caps, handle)
	h.l.mu.Lock()
	delete(h.l.servers, "Lint")
	s.lang, s.extra, s.argv = "Go", true, []string{"fakelint"}
	s.xdocs = map[*document]*extraDoc{h.d: {opened: true, version: h.d.version, lspVer: 1}}
	if h.l.extras == nil {
		h.l.extras = map[string][]*server{}
	}
	h.l.extras["Go"] = append(h.l.extras["Go"], s)
	h.l.mu.Unlock()
	return s, srv
}

func diag(l1, c1, l2, c2, severity int, source, message string) map[string]any {
	return map[string]any{"range": rng(l1, c1, l2, c2), "severity": severity, "source": source, "message": message}
}

// A file's problems are one per range: the language's own server's stay, an extra's on a range it
// already reports is dropped, and of two extras on one range the more severe stays.
func TestExtraDiagnosticsAreMergedOnePerRange(t *testing.T) {
	h := newHarness(t, moreFeatures, `{}`, sample, nil)
	_, lint := addFakeExtra(t, h, `{"textDocumentSync":1}`, nil)
	_, spell := addFakeExtra(t, h, `{"textDocumentSync":1}`, nil)
	uri := fileURI(harnessPath)
	h.srv.notify("textDocument/publishDiagnostics", map[string]any{"uri": uri, "diagnostics": []any{
		diag(2, 11, 2, 16, 1, "compiler", "declared and not used")}})
	h.host.request("file-diagnostics")
	lint.notify("textDocument/publishDiagnostics", map[string]any{"uri": uri, "diagnostics": []any{
		diag(2, 11, 2, 16, 2, "lint", "unused variable"), // the compiler's range: dropped
		diag(0, 0, 0, 7, 3, "lint", "package comment missing"),
		diag(1, 0, 1, 4, 2, "lint", "weak warning")}})
	h.host.request("file-diagnostics")
	spell.notify("textDocument/publishDiagnostics", map[string]any{"uri": uri, "diagnostics": []any{
		diag(1, 0, 1, 4, 1, "spell", "strong error")}}) // more severe than lint's on that range
	r := h.host.request("file-diagnostics")
	body := string(r.body)
	for _, want := range []string{"declared and not used", "package comment missing", "strong error"} {
		if strings.Count(body, want) != 1 {
			t.Fatalf("%q not once in %q", want, body)
		}
	}
	for _, not := range []string{"unused variable", "weak warning"} {
		if strings.Contains(body, not) {
			t.Fatalf("%q in %q", not, body)
		}
	}
	// the language's server clears its own: the extras' on that range come back
	h.srv.notify("textDocument/publishDiagnostics", map[string]any{"uri": uri, "diagnostics": []any{}})
	body = string(h.host.request("file-diagnostics").body)
	if !strings.Contains(body, "unused variable") || strings.Contains(body, "declared and not used") {
		t.Fatalf("%q", body)
	}
	// an extra that stops takes only its own with it
	h.l.dropDiagnostics(h.l.extras["Go"][0])
	body = string(h.host.request("file-diagnostics").body)
	if strings.Contains(body, "lint") || !strings.Contains(body, "strong error") {
		t.Fatalf("%q", body)
	}
}

// The language's own server is not given an extra's diagnostics as a code action's context, and
// an extra gets only its own.
func TestExtraCodeActionsAreAddedWithoutRepeats(t *testing.T) {
	var ownContext, extraContext string
	fix := func(title, text string) map[string]any {
		return map[string]any{"title": title, "kind": "quickfix", "edit": map[string]any{"changes": map[string]any{
			fileURI(harnessPath): []any{map[string]any{"range": rng(0, 0, 0, 7), "newText": text}}}}}
	}
	h := newHarness(t, moreFeatures, `{"codeActionProvider":true}`, sample,
		func(f *fakeLSP, method string, id, params json.RawMessage) (any, bool) {
			if method == "textDocument/codeAction" {
				ownContext = string(params)
				return []any{fix("Remove unused", "own")}, true
			}
			return nil, false
		})
	_, lint := addFakeExtra(t, h, `{"textDocumentSync":1,"codeActionProvider":true}`,
		func(f *fakeLSP, method string, id, params json.RawMessage) (any, bool) {
			if method == "textDocument/codeAction" {
				extraContext = string(params)
				return []any{fix("Remove unused", "dup"), fix("Add package comment", "lint"),
					map[string]any{"title": "Open the docs", "command": map[string]any{"title": "x", "command": "lint.docs"}},
					map[string]any{"title": "Other file", "edit": map[string]any{"changes": map[string]any{
						"file:///elsewhere.go": []any{map[string]any{"range": rng(0, 0, 0, 1), "newText": "x"}}}}}}, true
			}
			return nil, false
		})
	uri := fileURI(harnessPath)
	h.srv.notify("textDocument/publishDiagnostics", map[string]any{"uri": uri, "diagnostics": []any{
		diag(2, 11, 2, 16, 1, "compiler", "declared and not used")}})
	h.host.request("file-diagnostics")
	lint.notify("textDocument/publishDiagnostics", map[string]any{"uri": uri, "diagnostics": []any{
		diag(0, 0, 0, 7, 3, "lint", "package comment missing")}})
	h.host.request("file-diagnostics")
	h.l.mu.Lock()
	ids := append([]string{}, h.l.diags[harnessPath].ids...)
	h.l.mu.Unlock()
	acts := h.l.CodeActions(h.l.ext, flintext.CodeActionsRequest{Doc: 1, Version: 1, Diagnostics: ids,
		Range: flintext.Range{Start: flintext.Pos{Line: 1, Col: 1}, End: flintext.Pos{Line: 4, Col: 1}}})
	var titles []string
	for _, a := range acts {
		titles = append(titles, a.Title)
		if a.Edit == nil || len(a.Edit.Files) != 1 || a.Edit.Files[0].Target.Doc != 1 {
			t.Fatalf("%+v", a)
		}
	}
	if strings.Join(titles, "|") != "Remove unused|Add package comment" {
		t.Fatalf("%q", titles)
	}
	if acts[0].Edit.Files[0].Edits[0].Text != "own" {
		t.Fatalf("the language's own fix should win: %+v", acts[0].Edit)
	}
	if strings.Contains(ownContext, "package comment missing") || !strings.Contains(ownContext, "declared and not used") {
		t.Fatalf("own context %s", ownContext)
	}
	if strings.Contains(extraContext, "declared and not used") || !strings.Contains(extraContext, "package comment missing") {
		t.Fatalf("extra context %s", extraContext)
	}
}

// An extra hears a document whole: didChange with the full text after an edit, didSave, didClose.
func TestExtraIsSentTheDocument(t *testing.T) {
	h := newHarness(t, moreFeatures, `{}`, sample, nil)
	caps := `{"textDocumentSync":{"openClose":true,"change":2,"save":true}}`
	s, lint := addFakeExtra(t, h, caps, nil)
	if err := s.loadSynchronization(json.RawMessage(`{"capabilities":` + caps + `}`)); err != nil {
		t.Fatal(err)
	}
	s.xmu.Lock()
	s.xdocs = map[*document]*extraDoc{}
	s.xmu.Unlock()
	h.d.syncMu.Lock()
	h.l.syncExtrasLocked(h.d)
	h.d.syncMu.Unlock()
	open := lint.await("textDocument/didOpen")
	if td := open["params"].(map[string]any)["textDocument"].(map[string]any); td["text"] != sample || td["languageId"] != "go" {
		t.Fatalf("%v", td)
	}
	h.l.mu.Lock()
	h.d.text, h.d.version, h.d.extraSave = []byte(sample+"// more\n"), 2, true
	h.l.mu.Unlock()
	h.d.syncMu.Lock()
	h.l.syncExtrasLocked(h.d)
	h.d.syncMu.Unlock()
	change := lint.await("textDocument/didChange")
	changes := change["params"].(map[string]any)["contentChanges"].([]any)
	if len(changes) != 1 || changes[0].(map[string]any)["text"] != sample+"// more\n" || changes[0].(map[string]any)["range"] != nil {
		t.Fatalf("%v", changes)
	}
	lint.await("textDocument/didSave")
	h.l.closeExtras(h.d)
	lint.await("textDocument/didClose")
}

func TestExtrasInLspIni(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lsp.ini")
	os.WriteFile(path, []byte("[servers]\nGo = gopls\n"), 0o600)
	if err := editExtras(path, []string{"TypeScript", "JavaScript"}, "oxlint", []string{"/x/oxlint", "--lsp"}); err != nil {
		t.Fatal(err)
	}
	if err := editExtras(path, []string{"TypeScript"}, "biome", []string{"biome", "lsp-proxy"}); err != nil {
		t.Fatal(err)
	}
	config, err := readConfig(path)
	if err != nil || len(config) != 1 || config["Go"][0] != "gopls" {
		t.Fatalf("%v %v", config, err)
	}
	extras, _ := readExtras(path)
	if len(extras["TypeScript"]) != 2 || len(extras["JavaScript"]) != 1 || strings.Join(extras["JavaScript"][0], " ") != "/x/oxlint --lsp" {
		t.Fatalf("%v", extras)
	}
	// off keeps the line, so the page can turn it on again; on writes it back
	editExtras(path, []string{"TypeScript", "JavaScript"}, "oxlint", []string{"off", "/x/oxlint", "--lsp"})
	extras, _ = readExtras(path)
	if cmd, off := extraCommand(extras["JavaScript"][0]); !off || cmd[0] != "/x/oxlint" {
		t.Fatalf("%v", extras)
	}
	editExtras(path, []string{"TypeScript", "JavaScript"}, "oxlint", nil)
	extras, _ = readExtras(path)
	if len(extras["JavaScript"]) != 0 || len(extras["TypeScript"]) != 1 || extras["TypeScript"][0][0] != "biome" {
		t.Fatalf("%v", extras)
	}
}

// A linter the Formatters & Linters extension runs for the language is not started as a server
func TestExtraSkipsALinterInUse(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "flint-editor--lsp")
	os.MkdirAll(filepath.Join(root, "flint-editor--format"), 0o700)
	os.MkdirAll(state, 0o700)
	os.WriteFile(filepath.Join(root, "flint-editor--format", "format.ini"),
		[]byte("[formatters]\nTypeScript = prettier\n\n[linters]\nTypeScript = eslint, oxlint\nGo = golangci-lint\n"), 0o600)
	if got := lintersInUse(state, "TypeScript"); !got["eslint"] || !got["oxlint"] || got["prettier"] || len(got) != 2 {
		t.Fatalf("%v", got)
	}
	l := &lsp{state: state, config: map[string][]string{}, servers: map[string]*server{},
		extraConfig: map[string][][]string{"TypeScript": {{"vscode-eslint-language-server", "--stdio"}, {"typescript-language-server", "--stdio"}}}}
	l.mu.Lock()
	list := l.extrasForLocked("TypeScript")
	why := l.extraSkipped["TypeScript\x00vscode-eslint-language-server"]
	l.mu.Unlock()
	// eslint lints there already, and the language's own server is never its own extra
	if len(list) != 0 || !strings.Contains(why, "eslint already lints TypeScript") {
		t.Fatalf("%v %q", list, why)
	}
}
