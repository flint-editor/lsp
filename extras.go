package main

// Servers beside a language's own. A language has one server that answers everything (main.go);
// lsp.ini's [extra] names more that run with it and add only problems and their fixes: linters
// with a language-server mode (oxlint, biome, eslint, rubocop, tflint). Hover, completion,
// navigation, rename and formatting stay with the language's own server, so nothing is answered
// twice, and a file's problems are merged one per range (diagnostics.go).
//
//	[extra]
//	TypeScript = oxlint --lsp
//	TypeScript = biome lsp-proxy
//
// An extra is sent each open document of its language whole (didOpen, then didChange with the
// full text), apart from the incremental synchronization of the language's own server.
//
// A linter that the Formatters & Linters extension already runs for the language should not be
// started here too (lintersInUse). flint's sandbox does not let one extension read another's
// state folder today, so that check finds nothing and both report: it takes effect when flint
// grants the read.

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/flint-editor/extension-protocol/go/flintext"
)

// extraDoc is a document as an extra server has it
type extraDoc struct {
	opened   bool
	version  int64 // flint's version of the text it has
	lspVer   int
	resultID string
	timer    *time.Timer
}

// linterTools names the command-line linter a server is the language-server mode of, when the
// two are named differently
var linterTools = map[string]string{
	"vscode-eslint-language-server": "eslint",
	"golangci-lint-langserver":      "golangci-lint",
}

func linterTool(program string) string {
	if t := linterTools[program]; t != "" {
		return t
	}
	return program
}

// everyServerLocked are the servers that were started, the languages' own and the extras.
// Called with l.mu held.
func (l *lsp) everyServerLocked() []*server {
	var out []*server
	for _, s := range l.servers {
		if s != nil {
			out = append(out, s)
		}
	}
	for _, list := range l.extras {
		out = append(out, list...)
	}
	return out
}

// takeExtrasLocked forgets the extras of the languages (of all with nil) and returns them to be
// stopped. Called with l.mu held.
func (l *lsp) takeExtrasLocked(langs map[string]bool) []*server {
	var out []*server
	for lang, list := range l.extras {
		if langs == nil || langs[lang] {
			out = append(out, list...)
			delete(l.extras, lang)
		}
	}
	return out
}

// readExtras reads lsp.ini's [extra]: LANGUAGE = COMMAND, a line per server, as [servers] writes
// a command. A line that cannot be read is left out.
func readExtras(path string) (map[string][][]string, error) {
	data, err := configBytes(path)
	if err != nil {
		return nil, err
	}
	out := map[string][][]string{}
	section := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = line
			continue
		}
		key, value, found := strings.Cut(line, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if section != "[extra]" || !found || key == "" {
			continue
		}
		var argv []string
		if strings.HasPrefix(value, "[") {
			if json.Unmarshal([]byte(value), &argv) != nil {
				continue
			}
		} else {
			argv = strings.Fields(value)
		}
		if cmd, _ := extraCommand(argv); len(cmd) == 0 || cmd[0] == "" {
			continue
		}
		out[key] = append(out[key], argv)
	}
	return out, nil
}

// extraCommand is an [extra] line's command, and whether the line turns it off ("off COMMAND":
// kept so the Language Servers page can turn it on again)
func extraCommand(argv []string) ([]string, bool) {
	if len(argv) > 0 && argv[0] == "off" {
		return argv[1:], true
	}
	return argv, false
}

// editExtras sets lsp.ini's [extra] lines of a program for the languages: its command (after
// "off" when it is turned off), or none with a nil argv. The rest of the file stays as it is.
func editExtras(path string, langs []string, program string, argv []string) error {
	if err := ensureConfig(path); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	want := map[string]bool{}
	for _, lang := range langs {
		want[lang] = true
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	var out []string
	section, last := "", -1
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") {
			section = t
			out = append(out, line)
			if t == "[extra]" {
				last = len(out) - 1
			}
			continue
		}
		if section == "[extra]" && t != "" && !strings.HasPrefix(t, "#") && !strings.HasPrefix(t, ";") {
			key, value, _ := strings.Cut(t, "=")
			words := strings.Fields(strings.Trim(strings.TrimSpace(value), "[]"))
			if len(words) > 1 && strings.Trim(words[0], `",`) == "off" {
				words = words[1:]
			}
			if want[strings.TrimSpace(key)] && len(words) > 0 && baseName(strings.Trim(words[0], `",`)) == program {
				continue
			}
			last = len(out)
		}
		out = append(out, line)
	}
	if argv != nil {
		if last < 0 {
			out = append(out, "", "[extra]")
			last = len(out) - 1
		}
		var add []string
		sorted := append([]string{}, langs...)
		sort.Strings(sorted)
		for _, lang := range sorted {
			add = append(add, lang+" = "+commandValue(argv))
		}
		out = append(out[:last+1], append(add, out[last+1:]...)...)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(out, "\n")+"\n"), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// lintersInUse are the linters the Formatters & Linters extension runs for a language, from the
// format.ini it keeps ([linters] LANGUAGE = NAME[, NAME]); none when it is not installed or the
// file cannot be read, which is every time under flint's sandbox as it stands
func lintersInUse(state, lang string) map[string]bool {
	out := map[string]bool{}
	if state == "" {
		return out
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(state), "flint-editor--format", "format.ini"))
	if err != nil {
		return out
	}
	section := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section = line
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if section != "[linters]" || !found || strings.TrimSpace(key) != lang {
			continue
		}
		for _, name := range strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
			out[name] = true
		}
	}
	return out
}

// extrasForLocked returns the extras of a language, starting them on first use. One whose program
// is the language's own server, that is named twice, that is not installed, or whose linter the
// Formatters & Linters extension already runs is not started. Called with l.mu held.
func (l *lsp) extrasForLocked(lang string) []*server {
	if l.stopping {
		return nil
	}
	if list, ok := l.extras[lang]; ok {
		return list
	}
	if l.extras == nil {
		l.extras = map[string][]*server{}
	}
	if l.extraSkipped == nil {
		l.extraSkipped = map[string]string{}
	}
	list := []*server{}
	commands := l.extraConfig[lang]
	if len(commands) > 0 {
		seen := map[string]bool{}
		own := l.config[lang]
		if own == nil {
			own = servers[lang]
		}
		if len(own) > 0 {
			seen[baseName(own[0])] = true
		}
		linters := lintersInUse(l.state, lang)
		for _, argv := range commands {
			argv, off := extraCommand(argv)
			name := baseName(argv[0])
			key := lang + "\x00" + name
			delete(l.extraSkipped, key)
			if off || seen[name] {
				continue
			}
			seen[name] = true
			if tool := linterTool(name); linters[tool] {
				l.extraSkipped[key] = tool + " already lints " + lang + " on the Formatters & Linters page"
				continue
			}
			if _, err := exec.LookPath(argv[0]); err != nil {
				continue
			}
			s := newExtraServer(l, lang, argv)
			list = append(list, s)
			go func() {
				s.start()
				if s.ready.Load() {
					l.openExtraDocs(s)
				}
			}()
		}
	}
	l.extras[lang] = list
	if len(list) > 0 {
		l.serversChanged()
	}
	return list
}

// newExtraServer is a server that runs beside the language's own: it never owns the language's
// status text or progress
func newExtraServer(l *lsp, lang string, argv []string) *server {
	s := &server{l: l, lang: lang, argv: argv, extra: true, xdocs: map[*document]*extraDoc{},
		pending: map[int]chan json.RawMessage{}, readyCh: make(chan struct{}), done: make(chan struct{}),
		writeGate: make(chan struct{}, 1), cancels: make(chan int, 128), waitDone: make(chan struct{}),
		registrations: map[string]capabilityRegistration{}}
	l.statusMu.Lock()
	l.initStatusLocked()
	l.statusGeneration++
	s.generation = l.statusGeneration // its own, never the language's active one
	l.statusMu.Unlock()
	return s
}

// openExtraDocs gives an extra that just became ready the open documents of its language
func (l *lsp) openExtraDocs(s *server) {
	l.mu.Lock()
	var docs []*document
	for _, d := range l.docs {
		if d.lang == s.lang {
			docs = append(docs, d)
		}
	}
	l.mu.Unlock()
	for _, d := range docs {
		d.syncMu.Lock()
		l.syncExtrasLocked(d)
		d.syncMu.Unlock()
	}
}

// syncExtrasLocked brings the extras of the document's language to its text. Called with
// d.syncMu held, so a document's messages to a server go in order.
func (l *lsp) syncExtrasLocked(d *document) {
	l.mu.Lock()
	if l.stopping || l.docs[d.id] != d || d.text == nil {
		l.mu.Unlock()
		return
	}
	list := l.extrasForLocked(d.lang)
	text, version, saved := d.text, d.version, d.extraSave
	d.extraSave = false
	l.mu.Unlock()
	for _, s := range list {
		s.syncExtra(d, text, version, saved)
	}
}

func (s *server) syncExtra(d *document, text []byte, version int64, saved bool) {
	if !s.ready.Load() {
		return
	}
	options, _, _ := s.synchronizationFor(selectorFor(d))
	uri := fileURI(d.path)
	s.xmu.Lock()
	defer s.xmu.Unlock()
	x := s.xdocs[d]
	if x == nil {
		x = &extraDoc{}
		s.xdocs[d] = x
	}
	changed := false
	switch {
	case !x.opened:
		if !options.openClose {
			return
		}
		x.lspVer = 1
		s.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uri, "languageId": languageIDs[d.lang], "version": x.lspVer, "text": string(text)}})
		x.opened, x.version, changed = true, version, true
	case x.version != version && options.change != 0:
		x.lspVer++
		s.notify("textDocument/didChange", map[string]any{"textDocument": map[string]any{"uri": uri, "version": x.lspVer},
			"contentChanges": []map[string]any{{"text": string(text)}}})
		x.version, changed = version, true
	}
	if saved && options.save && x.version == version {
		params := map[string]any{"textDocument": map[string]any{"uri": uri}}
		if options.includeText {
			params["text"] = string(text)
		}
		s.notify("textDocument/didSave", params)
	}
	if changed || saved {
		s.schedulePullLocked(d, x)
	}
}

// closeExtras tells the extras a document closed and takes their problems out of its file's set
// (they report on open documents only)
func (l *lsp) closeExtras(d *document) {
	l.mu.Lock()
	list := append([]*server{}, l.extras[d.lang]...)
	l.mu.Unlock()
	for _, s := range list {
		s.xmu.Lock()
		x := s.xdocs[d]
		delete(s.xdocs, d)
		s.xmu.Unlock()
		if x == nil {
			continue
		}
		if x.timer != nil {
			x.timer.Stop()
		}
		if x.opened && s.ready.Load() {
			s.notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": fileURI(d.path)}})
		}
		l.dropPart(s, d.path)
	}
}

// schedulePullLocked asks an extra for the document's diagnostics a moment after it last changed,
// when it gives them on request. Called with s.xmu held.
func (s *server) schedulePullLocked(d *document, x *extraDoc) {
	if !s.l.has(flintext.FeatureFileDiagnostics) || !s.supports("textDocument/diagnostic", selectorFor(d)) {
		return
	}
	if x.timer != nil {
		x.timer.Stop()
	}
	x.timer = time.AfterFunc(pullDelay, func() { s.pullExtra(d) })
}

// repullExtra asks again for every document the extra has open (workspace/diagnostic/refresh)
func (s *server) repullExtra() {
	s.xmu.Lock()
	defer s.xmu.Unlock()
	for d, x := range s.xdocs {
		if x.opened {
			s.schedulePullLocked(d, x)
		}
	}
}

func (s *server) pullExtra(d *document) {
	l := s.l
	l.mu.Lock()
	if l.stopping || l.docs[d.id] != d || d.text == nil {
		l.mu.Unlock()
		return
	}
	id, version, text, path := d.id, d.version, d.text, d.path
	l.mu.Unlock()
	s.xmu.Lock()
	x := s.xdocs[d]
	if x == nil || !x.opened || x.version != version {
		s.xmu.Unlock()
		return // a newer text is on its way to it, and asks again
	}
	previous := x.resultID
	s.xmu.Unlock()
	params := map[string]any{"textDocument": map[string]any{"uri": fileURI(path)}}
	if previous != "" {
		params["previousResultId"] = previous
	}
	res, err := s.callFor(5*time.Second, "textDocument/diagnostic", params)
	var report documentReport
	if err != nil || json.Unmarshal(res, &report) != nil {
		return
	}
	s.xmu.Lock()
	if x := s.xdocs[d]; x != nil {
		x.resultID = report.ResultID
	}
	s.xmu.Unlock()
	if report.Kind == "full" {
		l.mu.Lock()
		kept := l.keepPartLocked(s, path, report.Items)
		l.mu.Unlock()
		l.queueDiagnostics(diagnosticsJob{server: s, path: path, kept: kept, doc: id, version: version, text: text})
	}
	for uri, r := range report.Related {
		if p := uriPath(uri); r.Kind == "full" && filepath.IsAbs(p) {
			l.keepFileDiagnostics(s, p, r.Items)
		}
	}
}

// ---- the extras' code actions

// ownDiagnostics are the diagnostics of the file's set that came from s: those flint names, or
// without ids those that touch the range
func (l *lsp) ownDiagnostics(s *server, path string, ids []string, byID bool, start, end lspPosition) []json.RawMessage {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []json.RawMessage{}
	k := l.diags[path]
	if k == nil {
		return out
	}
	named := map[string]bool{}
	for _, id := range ids {
		named[id] = true
	}
	for i, raw := range k.raw {
		if i >= len(k.from) || k.from[i] != s {
			continue
		}
		if byID {
			if named[k.ids[i]] {
				out = append(out, raw)
			}
			continue
		}
		var x struct {
			Range lspRange `json:"range"`
		}
		if json.Unmarshal(raw, &x) == nil && !before(x.Range.End, start) && !before(end, x.Range.Start) {
			out = append(out, raw)
		}
	}
	return out
}

// extraEdit is an extra's WorkspaceEdit as flint's, when it only changes the text of the document
// it was asked about: a linter's fix. Anything else (other files, file operations) is refused.
func extraEdit(raw json.RawMessage, doc flintext.Doc, path string, version int64, text []byte, label string) (*flintext.WorkspaceEdit, bool) {
	type textEdit struct {
		Range   lspRange `json:"range"`
		NewText string   `json:"newText"`
	}
	var w struct {
		Changes         map[string][]textEdit `json:"changes"`
		DocumentChanges []struct {
			Kind         string `json:"kind"`
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
			Edits []textEdit `json:"edits"`
		} `json:"documentChanges"`
	}
	if json.Unmarshal(raw, &w) != nil {
		return nil, false
	}
	var edits []flintext.TextEdit
	add := func(uri string, list []textEdit) bool {
		if filepath.Clean(uriPath(uri)) != filepath.Clean(path) {
			return false
		}
		for _, e := range list {
			edits = append(edits, flintext.TextEdit{Range: flintRange(text, e.Range), Text: e.NewText})
		}
		return true
	}
	if len(w.DocumentChanges) > 0 {
		for _, c := range w.DocumentChanges {
			if c.Kind != "" || !add(c.TextDocument.URI, c.Edits) {
				return nil, false
			}
		}
	} else {
		for uri, list := range w.Changes {
			if !add(uri, list) {
				return nil, false
			}
		}
	}
	if len(edits) == 0 {
		return nil, false
	}
	out := &flintext.WorkspaceEdit{Label: label}
	out.AddDoc(doc, version, edits...)
	return out, true
}

// addExtraActions adds the extras' code actions for the request to the language's own server's:
// fixes that edit the document, and ones the extra resolves to such an edit. One with a title
// already in the list is left out.
func (l *lsp) addExtraActions(req flintext.CodeActionsRequest, out []flintext.Action) []flintext.Action {
	l.mu.Lock()
	d := l.docs[req.Doc]
	if d == nil || l.stopping || d.version != req.Version || d.text == nil {
		l.mu.Unlock()
		return out
	}
	list := append([]*server{}, l.extras[d.lang]...)
	text, path, lang, version := d.text, d.path, d.lang, d.version
	l.mu.Unlock()
	if len(list) == 0 {
		return out
	}
	titles := map[string]bool{}
	for _, a := range out {
		titles[a.Title] = true
	}
	start, end := lspPos(text, byteOffset(text, req.Range.Start)), lspPos(text, byteOffset(text, req.Range.End))
	wait := waitActionsInvoked
	if req.Trigger == "auto" {
		wait = waitActionsAuto
	}
	byID := l.has(flintext.FeatureFileDiagnostics)
	sel := selectorFor(d)
	var pending []actionData
	var waiting []int // the actions of out that pending resolves, in its order
	for _, s := range list {
		if !s.ready.Load() || !s.supports("textDocument/codeAction", sel) {
			continue
		}
		s.xmu.Lock()
		x := s.xdocs[d]
		synced := x != nil && x.opened && x.version == version
		s.xmu.Unlock()
		if !synced {
			continue
		}
		ctx := map[string]any{"diagnostics": l.ownDiagnostics(s, path, req.Diagnostics, byID, start, end), "triggerKind": 1}
		if req.Trigger == "auto" {
			ctx["triggerKind"] = 2
		}
		if len(req.Kinds) > 0 {
			ctx["only"] = req.Kinds
		}
		res, err := s.callFor(wait, "textDocument/codeAction", map[string]any{
			"textDocument": map[string]any{"uri": fileURI(path)},
			"range":        map[string]any{"start": start, "end": end}, "context": ctx})
		if err != nil || len(res) == 0 || string(res) == "null" {
			continue
		}
		raws, err := boundedRawArray(res, flintext.MaxActions)
		if err != nil {
			continue
		}
		resolves := s.supports("codeAction/resolve", sel)
		for _, raw := range raws {
			var a lspAction
			if len(out) >= flintext.MaxActions || json.Unmarshal(raw, &a) != nil || a.Title == "" || titles[a.Title] || a.Disabled != nil || bareActionCommand(a) {
				continue
			}
			act := flintext.Action{Kind: actionKind11(a), Title: a.Title, Preferred: a.IsPreferred}
			if byID {
				act.Fixes = l.diagnosticIDs(path, a.Diagnostics)
			}
			switch {
			case actionHasEdit(a):
				edit, ok := extraEdit(a.Edit, req.Doc, path, version, text, a.Title)
				if !ok {
					continue
				}
				act.Edit = edit
			case resolves && hasData(a):
				action := a
				pending = append(pending, actionData{Lang: lang, Doc: req.Doc, Version: version, Resolve: &action, Extra: s})
				waiting = append(waiting, len(out))
			default:
				continue
			}
			titles[a.Title] = true
			out = append(out, act)
		}
	}
	if len(pending) > 0 {
		serial := l.keepActions(pending)
		for i, at := range waiting {
			out[at].Resolve = actionKey(serial, i)
		}
	}
	return out
}

// resolveExtraAction asks the extra for the rest of one of its actions
func (l *lsp) resolveExtraAction(req flintext.CodeActionResolveRequest, a actionData) (flintext.ResolvedAction, error) {
	s := a.Extra
	l.mu.Lock()
	d := l.docs[req.Doc]
	current := d != nil && d.version == req.Version && d.version == a.Version && d.text != nil
	var text []byte
	var path string
	if current {
		text, path = d.text, d.path
	}
	l.mu.Unlock()
	if !current || !s.ready.Load() {
		return flintext.ResolvedAction{}, errors.New("The document changed before resolving the code action")
	}
	raw, err := s.callFor(waitActionResolve, "codeAction/resolve", a.Resolve)
	if err != nil {
		return flintext.ResolvedAction{}, err
	}
	var resolved lspAction
	if raw = bytes.TrimSpace(raw); len(raw) == 0 || raw[0] != '{' || json.Unmarshal(raw, &resolved) != nil || !actionHasEdit(resolved) {
		return flintext.ResolvedAction{}, errors.New("This code action has no edit")
	}
	edit, ok := extraEdit(resolved.Edit, req.Doc, path, req.Version, text, a.Resolve.Title)
	if !ok {
		return flintext.ResolvedAction{}, errors.New("This code action changes more than this document")
	}
	return flintext.ResolvedAction{Edit: edit}, nil
}

// ---- the Language Servers page

// extraRows are the page's rows for the servers of lsp.ini's [extra], one per program
func (l *lsp) extraRows() ([]serverRow, []rowMeta) {
	type group struct {
		argv    []string
		langs   []string
		off     bool
		skipped string
		live    liveServer
	}
	groups := map[string]*group{}
	var order []string
	l.mu.Lock()
	langs := make([]string, 0, len(l.extraConfig))
	for lang := range l.extraConfig {
		langs = append(langs, lang)
	}
	sort.Strings(langs)
	for _, lang := range langs {
		for _, line := range l.extraConfig[lang] {
			argv, off := extraCommand(line)
			name := baseName(argv[0])
			g := groups[name]
			if g == nil {
				g = &group{argv: argv, off: off}
				groups[name] = g
				order = append(order, name)
			}
			g.langs = append(g.langs, lang)
			g.off = g.off && off
			if why := l.extraSkipped[lang+"\x00"+name]; why != "" {
				g.skipped = why
			}
			for _, s := range l.extras[lang] {
				if s.name() != name {
					continue
				}
				s.stateMu.Lock()
				ls := liveServer{started: true, ready: s.ready.Load(), ended: s.ended.Load(), reason: s.endReason}
				if s.cmd != nil && s.cmd.Process != nil && !s.processExited.Load() {
					ls.pid = s.cmd.Process.Pid
				}
				s.stateMu.Unlock()
				ls.log = s.logName()
				if !g.live.started || (ls.ready && !ls.ended) {
					g.live = ls
				}
			}
		}
	}
	l.mu.Unlock()
	var rows []serverRow
	var metas []rowMeta
	for _, name := range order {
		g := groups[name]
		row := serverRow{id: idWord(name), name: name, langs: strings.Join(g.langs, ", ")}
		path, err := exec.LookPath(g.argv[0])
		if err == nil {
			row.path = strings.Join(append([]string{path}, g.argv[1:]...), " ")
		}
		switch {
		case g.off:
			row.state = "off"
		case g.skipped != "":
			row.state, row.errorT = "off", g.skipped
		case g.live.started && g.live.ready && !g.live.ended:
			row.state, row.pid, row.log = "running", g.live.pid, g.live.log
		case g.live.started && g.live.ended && g.live.reason != "":
			row.state, row.errorT, row.log = "failed", g.live.reason, g.live.log
		case g.live.started && !g.live.ended:
			row.state, row.pid, row.log = "starting", g.live.pid, g.live.log
		case err != nil:
			row.state, row.errorT = "missing", name+" is not on the PATH"
		default:
			row.state = "idle"
		}
		rows = append(rows, row)
		metas = append(metas, rowMeta{langs: g.langs, argv: g.argv, program: g.argv[0], configured: true, extra: true, note: g.skipped})
	}
	return rows, metas
}

// extraAction does a page action on a row of [extra]; it reports whether the action was its own
func (l *lsp) extraAction(action string, m rowMeta) bool {
	name := baseName(m.program)
	path := filepath.Join(l.state, "lsp.ini")
	var argv []string
	done := ""
	switch action {
	case "disable":
		argv, done = append([]string{"off"}, m.argv...), name+" turned off"
	case "enable":
		argv, done = m.argv, name+" turned on"
	default:
		return false
	}
	if err := editExtras(path, m.langs, name, argv); err != nil {
		l.configError(err)
		return true
	}
	l.restartLangs(m.langs)
	l.ext.Toast(done)
	return true
}
