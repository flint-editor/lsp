package main

// What the Language Servers page asks for ("0 lsp-action ACTION ID"): turning a server off and on,
// restarting it, using a server found on the PATH, ignoring one, and installing or updating one
// from the registry. Every change is a line of lsp.ini, so the file stays the one place servers are
// chosen; the page then gets a new list.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/flint-editor/extension-protocol/go/flintext"
)

// alternatives are the other servers the README lists per language: one found on the PATH and not
// in use is offered on the page
var alternatives = map[string][][]string{
	"Python":     {{"ty", "server"}, {"basedpyright-langserver", "--stdio"}, {"pylsp"}, {"jedi-language-server"}, {"ruff", "server"}, {"pyright-langserver", "--stdio"}},
	"TypeScript": {{"vtsls", "--stdio"}, {"deno", "lsp"}},
	"JavaScript": {{"vtsls", "--stdio"}, {"deno", "lsp"}},
	"C":          {{"ccls"}},
	"C++":        {{"ccls"}},
	"Ruby":       {{"ruby-lsp"}},
	"Haskell":    {{"haskell-language-server", "--lsp"}},
	"Nix":        {{"nixd"}},
}

// rowMeta is what an action needs to know of a row
type rowMeta struct {
	langs      []string
	argv       []string // the command; empty when off
	program    string
	found      bool
	configured bool
	pkgName    string // a catalog entry: the registry package to install
	extra      bool   // it runs beside the languages' own servers (extras.go)
	note       string // why an extra is not started
}

const ignoredFile = "lsp-ignored"

// foundRows are the alternatives on the PATH that no language uses, one row per program
func foundRows(config map[string][]string, inUse map[string]bool, ignored map[string]bool, lookPath func(string) (string, error)) ([]serverRow, []rowMeta) {
	type found struct {
		argv  []string
		langs []string
		path  string
	}
	byProg := map[string]*found{}
	var order []string
	langs := make([]string, 0, len(alternatives))
	for lang := range alternatives {
		langs = append(langs, lang)
	}
	sort.Strings(langs)
	for _, lang := range langs {
		if argv, ok := config[lang]; ok && len(argv) == 0 {
			continue // turned off: nothing to offer
		}
		for _, alt := range alternatives[lang] {
			prog := alt[0]
			if inUse[prog] || ignored[prog] {
				continue
			}
			path, err := lookPath(prog)
			if err != nil {
				continue
			}
			f, ok := byProg[prog]
			if !ok {
				f = &found{argv: alt, path: path}
				byProg[prog] = f
				order = append(order, prog)
			}
			f.langs = append(f.langs, lang)
		}
	}
	var rows []serverRow
	var metas []rowMeta
	for _, prog := range order {
		f := byProg[prog]
		rows = append(rows, serverRow{state: "found", id: idWord(prog), langs: strings.Join(f.langs, ", "), name: prog,
			source: "on the PATH", path: strings.Join(append([]string{f.path}, f.argv[1:]...), " ")})
		metas = append(metas, rowMeta{langs: f.langs, argv: f.argv, program: prog, found: true})
	}
	return rows, metas
}

func (l *lsp) ignoredPrograms() map[string]bool {
	out := map[string]bool{}
	data, _ := os.ReadFile(filepath.Join(l.state, ignoredFile))
	for _, line := range strings.Split(string(data), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out[line] = true
		}
	}
	return out
}

// serverActionEvent takes "0 lsp-action ACTION ID"
func (l *lsp) serverActionEvent(ev flintext.Event) bool {
	if ev.Name != "lsp-action" {
		return false
	}
	if len(ev.Args) >= 2 {
		go l.serverAction(ev.Args[0], ev.Args[1])
	}
	return true
}

func (l *lsp) rowMetaFor(id string) (rowMeta, bool) {
	l.rowsMu.Lock()
	defer l.rowsMu.Unlock()
	m, ok := l.rowMetas[id]
	return m, ok
}

func (l *lsp) serverAction(action, id string) {
	m, ok := l.rowMetaFor(id)
	if !ok && action == "install" {
		m, ok = l.catalogMeta(id)
	}
	if !ok {
		return
	}
	name := m.program
	if m.extra && l.extraAction(action, m) {
		return
	}
	switch action {
	case "disable":
		set := map[string]string{}
		for _, lang := range m.langs {
			set[lang] = "off"
		}
		l.changeServers(set, m.langs, name+" turned off")
	case "enable":
		set := map[string]string{}
		for _, lang := range m.langs {
			if argv, ok := l.configFor(lang); ok && len(argv) == 0 {
				set[lang] = "" // back to the default
			}
		}
		l.changeServers(set, m.langs, name+" turned on")
	case "restart":
		l.restartLangs(m.langs)
		l.ext.Toast(name + " restarted")
	case "use":
		set := map[string]string{}
		for _, lang := range m.langs {
			set[lang] = commandValue(m.argv)
		}
		l.changeServers(set, m.langs, fmt.Sprintf("%s is now the server for %s", name, strings.Join(m.langs, ", ")))
	case "ignore":
		f, err := os.OpenFile(filepath.Join(l.state, ignoredFile), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
		if err == nil {
			fmt.Fprintln(f, m.program)
			f.Close()
		}
		l.serversChanged()
	case "update", "install":
		l.installFor(m)
	case "log":
		l.ext.Toast(m.program + " has no log until it starts: its messages are in the Language Server extension's log (Extensions page)")
	}
}

func (l *lsp) configFor(lang string) ([]string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	argv, ok := l.config[lang]
	return argv, ok
}

// changeServers writes lsp.ini and restarts the languages' servers
func (l *lsp) changeServers(set map[string]string, langs []string, done string) {
	if err := editServers(filepath.Join(l.state, "lsp.ini"), set); err != nil {
		l.configError(err)
		return
	}
	l.restartLangs(langs)
	if done != "" {
		l.ext.Toast(done)
	}
}

// commandValue is a command as lsp.ini writes it: words, or a JSON array when one has a space
func commandValue(argv []string) string {
	for _, a := range argv {
		if a == "" || strings.ContainsAny(a, " \t\"[") {
			b, _ := json.Marshal(argv)
			return string(b)
		}
	}
	return strings.Join(argv, " ")
}

// editServers sets lines of lsp.ini's [servers] (an empty value removes the line), keeping the rest
// of the file as it is
func editServers(path string, set map[string]string) error {
	if len(set) == 0 {
		return nil
	}
	if err := ensureConfig(path); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	done := map[string]bool{}
	var out []string
	section, last := "", -1
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") {
			section = t
			out = append(out, line)
			if t == "[servers]" {
				last = len(out) - 1
			}
			continue
		}
		if section == "[servers]" && t != "" && !strings.HasPrefix(t, "#") && !strings.HasPrefix(t, ";") {
			key, _, _ := strings.Cut(t, "=")
			key = strings.TrimSpace(key)
			if v, ok := set[key]; ok {
				done[key] = true
				if v != "" {
					out = append(out, key+" = "+v)
					last = len(out) - 1
				}
				continue
			}
			last = len(out)
		}
		out = append(out, line)
	}
	if last < 0 {
		out = append(out, "[servers]")
		last = len(out) - 1
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var add []string
	for _, k := range keys {
		if !done[k] && set[k] != "" {
			add = append(add, k+" = "+set[k])
		}
	}
	out = append(out[:last+1], append(add, out[last+1:]...)...)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(out, "\n")+"\n"), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// restartLangs reads lsp.ini again and starts the languages' servers anew for their open documents;
// other servers keep running
func (l *lsp) restartLangs(langs []string) {
	commands, err := readConfig(filepath.Join(l.state, "lsp.ini"))
	if err != nil {
		l.configError(err)
		return
	}
	want := map[string]bool{}
	for _, lang := range langs {
		want[lang] = true
	}
	extraCommands, _ := readExtras(filepath.Join(l.state, "lsp.ini"))
	l.mu.Lock()
	l.config, l.extraConfig = commands, extraCommands
	var old []*server
	for lang, s := range l.servers {
		if !want[lang] {
			continue
		}
		if s != nil {
			l.retireStatus(s)
			old = append(old, s)
		}
		delete(l.servers, lang)
	}
	old = append(old, l.takeExtrasLocked(want)...)
	var docs []*document
	for _, d := range l.docs {
		if want[d.lang] {
			d.server = nil
			d.syncedServer = nil
			d.opened = false
			docs = append(docs, d)
		}
	}
	l.mu.Unlock()
	for _, s := range old {
		s.stop()
	}
	for _, d := range docs {
		go l.open(d)
	}
	l.scopeChanged()
}

// installFor installs the newest version of the row's server from the registry and points the
// row's languages at it
func (l *lsp) installFor(m rowMeta) {
	prog := baseName(m.program)
	if l.reg == nil {
		return
	}
	pkg := l.reg.forProgram(prog)
	if m.pkgName != "" {
		pkg = l.reg.named(m.pkgName)
	}
	if pkg == nil {
		l.ext.Toast("mason-registry has no recipe for " + prog)
		return
	}
	pl, err := planInstall(l.state, pkg, prog)
	if err != nil {
		l.ext.Toast("Cannot install " + prog + ": " + err.Error())
		return
	}
	l.rowsMu.Lock()
	if l.installing == nil {
		l.installing = map[string]bool{}
	}
	busy := l.installing[pkg.Name]
	l.installing[pkg.Name] = true
	l.rowsMu.Unlock()
	if busy {
		return
	}
	l.serversChanged() // the row says installing; the deferred call sends it again when it is done
	defer func() {
		l.rowsMu.Lock()
		delete(l.installing, pkg.Name)
		l.rowsMu.Unlock()
		l.serversChanged()
	}()
	var p int64
	if l.has(flintext.FeatureProgress) {
		p, _ = l.ext.Progress("status", false, "Installing "+prog+" "+pl.version)
		l.ext.ProgressSet(p, -1, pkg.sourceText())
		defer l.ext.ProgressEnd(p)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	bin, err := pl.run(ctx, &http.Client{Timeout: 10 * time.Minute})
	if err != nil {
		l.ext.Toast("Installing " + prog + " failed: " + err.Error())
		return
	}
	argv := []string{bin}
	if len(m.argv) > 1 {
		argv = append(argv, m.argv[1:]...)
	} else if d := defaultArgs(m.langs, prog); d != nil {
		argv = append(argv, d...)
	}
	if m.extra {
		// a linter's server: it runs beside the languages' own servers and replaces none
		if err := editExtras(filepath.Join(l.state, "lsp.ini"), m.langs, prog, argv); err != nil {
			l.configError(err)
			return
		}
		l.restartLangs(m.langs)
		l.ext.Toast(fmt.Sprintf("%s %s installed: it adds its problems beside the server for %s. If %s is also in use on the Formatters & Linters page, turn one of the two off", prog, pl.version, strings.Join(m.langs, ", "), linterTool(prog)))
		return
	}
	set := map[string]string{}
	for _, lang := range m.langs {
		set[lang] = commandValue(argv)
	}
	l.changeServers(set, m.langs, fmt.Sprintf("%s %s installed", prog, pl.version))
}

// defaultArgs are the arguments the default command of one of the languages gives the program
func defaultArgs(langs []string, prog string) []string {
	for _, lang := range langs {
		if d := servers[lang]; len(d) > 0 && baseName(d[0]) == prog {
			return d[1:]
		}
	}
	return nil
}
