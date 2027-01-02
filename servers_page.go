package main

// The Language Servers page (feature lsp-servers): the extension tells flint which servers it knows
// for the project's window, what each one is doing and where it came from, and flint draws the page.
// The list is sent whole, a moment after anything in it changes.

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const featureLspServers = "lsp-servers"

// a row of the list, in the order of the protocol's strings
type serverRow struct {
	state                                                  string // running idle starting off failed missing found
	id, langs, name, version, latest, source, path, errorT string
	pid                                                    int    // its process while it runs (lsp-processes)
	log                                                    string // its log once it started (servers_log.go)
}

// liveServer is what the extension knows of a language's server in this window
type liveServer struct {
	started bool // serverFor made one
	ready   bool
	ended   bool
	reason  string // why it ended on its own; empty when it was stopped
	pid     int    // its process while it runs, 0 when none
	log     string // its log, "" before it started
}

// buildServerRows groups the languages by their command (TypeScript and JavaScript share one
// server) and lists a group when lsp.ini names it, it runs or ran, or its program is on the PATH.
// Programs that are not installed and that nobody asked for are left to the page's catalog.
func buildServerRows(config, defaults map[string][]string, live map[string]liveServer, lookPath func(string) (string, error)) ([]serverRow, []rowMeta) {
	type group struct {
		argv       []string
		langs      []string
		configured bool
		off        bool
	}
	groups := map[string]*group{}
	var order []string
	add := func(lang string, argv []string, configured bool) {
		key := strings.Join(argv, "\x00")
		if len(argv) == 0 {
			key = "\x00off\x00" + lang
		}
		g, ok := groups[key]
		if !ok {
			g = &group{argv: argv, configured: configured, off: len(argv) == 0}
			groups[key] = g
			order = append(order, key)
		}
		g.langs = append(g.langs, lang)
		g.configured = g.configured || configured
	}
	langs := make([]string, 0, len(defaults)+len(config))
	seen := map[string]bool{}
	for lang := range defaults {
		langs = append(langs, lang)
		seen[lang] = true
	}
	for lang := range config {
		if !seen[lang] {
			langs = append(langs, lang)
		}
	}
	sort.Strings(langs)
	for _, lang := range langs {
		if argv, ok := config[lang]; ok {
			add(lang, argv, true)
		} else {
			add(lang, defaults[lang], false)
		}
	}
	var rows []serverRow
	var metas []rowMeta
	ids := map[string]int{}
	for _, key := range order {
		g := groups[key]
		row := serverRow{langs: strings.Join(g.langs, ", ")}
		if g.configured {
			row.source = "lsp.ini"
		}
		if g.off {
			// off for languages whose default server is known: name it after that one
			row.state = "off"
			if d := defaults[g.langs[0]]; len(d) > 0 {
				row.name = filepath.Base(d[0])
			} else {
				row.name = g.langs[0]
			}
		} else {
			row.name = filepath.Base(g.argv[0])
			path, err := lookPath(g.argv[0])
			if err == nil {
				row.path = strings.Join(append([]string{path}, g.argv[1:]...), " ")
			}
			state, reason, pid, log := "", "", 0, ""
			for _, lang := range g.langs {
				s := live[lang]
				switch {
				case s.started && s.ready && !s.ended:
					state, pid, log = "running", s.pid, s.log
				case s.started && s.ended && s.reason != "" && state != "running":
					state, reason, pid, log = "failed", s.reason, 0, s.log
				case s.started && !s.ended && state == "":
					state, pid, log = "starting", s.pid, s.log
				}
			}
			switch {
			case state != "":
				row.state, row.errorT, row.pid, row.log = state, reason, pid, log
			case err != nil && g.configured:
				row.state, row.errorT = "missing", row.name+" is not on the PATH"
			case err != nil:
				continue
			default:
				row.state = "idle"
			}
		}
		id := idWord(row.name)
		if n := ids[id]; n > 0 {
			ids[id] = n + 1
			id += "-" + strconv.Itoa(n+1)
		} else {
			ids[id] = 1
		}
		row.id = id
		rows = append(rows, row)
		meta := rowMeta{langs: g.langs, argv: g.argv, configured: g.configured, program: row.name}
		if !g.off {
			meta.program = g.argv[0]
		}
		metas = append(metas, meta)
	}
	return rows, metas
}

// idWord is s as visible ASCII without spaces (an id goes in a space-separated field)
func idWord(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r > 0x20 && r < 0x7f {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "server"
	}
	if b.Len() > 128 {
		return b.String()[:128]
	}
	return b.String()
}

// oneLine keeps a field to one line of at most 4096 bytes
func oneLine(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " ")
	s = strings.ReplaceAll(s, "\x00", "")
	if len(s) > 4096 {
		s = s[:4096]
		for len(s) > 0 && s[len(s)-1]&0xc0 == 0x80 {
			s = s[:len(s)-1]
		}
		if len(s) > 0 && s[len(s)-1] >= 0xc0 {
			s = s[:len(s)-1]
		}
	}
	return s
}

// encodeServerRows is the body of lsp-servers: N LF, then per row STATE and the eight lengths, LF,
// and the strings; with processes (flint agreed lsp-processes) each row's lengths go on with its
// PID, LOG_LEN and TYPES_LEN (no types: those are an adapter's), and its log follows its strings
func encodeServerRows(rows []serverRow, processes bool) []byte {
	if len(rows) > 256 {
		rows = rows[:256]
	}
	var b bytes.Buffer
	b.WriteString(strconv.Itoa(len(rows)))
	b.WriteByte('\n')
	for _, r := range rows {
		fields := []string{r.id, oneLine(r.langs), oneLine(r.name), oneLine(r.version), oneLine(r.latest),
			oneLine(r.source), oneLine(r.path), oneLine(r.errorT)}
		b.WriteString(r.state)
		for _, f := range fields {
			b.WriteByte(' ')
			b.WriteString(strconv.Itoa(len(f)))
		}
		if processes {
			log := oneLine(r.log)
			b.WriteString(" " + strconv.Itoa(r.pid) + " " + strconv.Itoa(len(log)) + " 0")
			fields = append(fields, log)
		}
		b.WriteByte('\n')
		for _, f := range fields {
			b.WriteString(f)
		}
	}
	return b.Bytes()
}

// serversChanged asks for the list to be sent again (the worker waits a moment to gather changes)
func (l *lsp) serversChanged() {
	if l == nil || l.serversWake == nil {
		return
	}
	select {
	case l.serversWake <- struct{}{}:
	default:
	}
}

// startServersWorker sends the list once at the start and after changes, when flint agreed
// lsp-servers
func (l *lsp) startServersWorker() {
	if !l.has(featureLspServers) {
		return
	}
	l.serversWake = make(chan struct{}, 1)
	wake := l.serversWake
	go func() {
		var last, lastCat []byte
		for range wake {
			time.Sleep(150 * time.Millisecond)
			select {
			case <-wake:
			default:
			}
			body := encodeServerRows(l.serverRows(), l.has(featureLspProcesses))
			if !bytes.Equal(body, last) {
				if _, err := l.ext.Request("lsp-servers", body, strconv.Itoa(len(body))); err == nil {
					last = body
				}
			}
			if cat := l.catalogBody(l.programsInUse()); cat != nil && !bytes.Equal(cat, lastCat) {
				if _, err := l.ext.Request("lsp-catalog", cat, strconv.Itoa(len(cat))); err == nil {
					lastCat = cat
				}
			}
		}
	}()
	l.serversChanged()
}

// programsInUse are the programs of the rows a language uses (not found ones)
func (l *lsp) programsInUse() map[string]bool {
	l.rowsMu.Lock()
	defer l.rowsMu.Unlock()
	out := map[string]bool{}
	for _, m := range l.rowMetas {
		if !m.found && len(m.argv) > 0 {
			out[baseName(m.argv[0])] = true
		}
	}
	return out
}

// serverRows is the list as it stands
func (l *lsp) serverRows() []serverRow {
	l.mu.Lock()
	config := make(map[string][]string, len(l.config))
	for k, v := range l.config {
		config[k] = v
	}
	live := map[string]liveServer{}
	for lang, s := range l.servers {
		if s == nil {
			continue
		}
		s.stateMu.Lock()
		ls := liveServer{started: true, ready: s.ready.Load(), ended: s.ended.Load(), reason: s.endReason}
		if s.cmd != nil && s.cmd.Process != nil && !s.processExited.Load() {
			ls.pid = s.cmd.Process.Pid
		}
		s.stateMu.Unlock()
		ls.log = s.logName()
		live[lang] = ls
	}
	l.mu.Unlock()
	rows, metas := buildServerRows(config, servers, live, exec.LookPath)
	inUse := map[string]bool{}
	for _, m := range metas {
		if len(m.argv) > 0 {
			inUse[baseName(m.argv[0])] = true
		}
	}
	frows, fmetas := foundRows(config, inUse, l.ignoredPrograms(), exec.LookPath)
	rows, metas = append(rows, frows...), append(metas, fmetas...)
	xrows, xmetas := l.extraRows()
	rows, metas = append(rows, xrows...), append(metas, xmetas...)
	uniqueIDs(rows)
	byID := map[string]rowMeta{}
	for i := range rows {
		l.describe(&rows[i], metas[i])
		if metas[i].extra {
			// (the page has no column for it: the source says how the row differs)
			row := &rows[i]
			row.source = strings.TrimPrefix(row.source+" · beside the language's server", " · ")
		}
		byID[rows[i].id] = metas[i]
	}
	l.rowsMu.Lock()
	l.rowMetas = byID
	l.rowsMu.Unlock()
	return rows
}

// describe fills a row's version, the registry's newer version and where it comes from
func (l *lsp) describe(row *serverRow, m rowMeta) {
	if len(m.argv) == 0 {
		return
	}
	var pkg *masonPackage
	if l.reg != nil {
		pkg = l.reg.forProgram(m.argv[0])
	}
	latest := ""
	if pkg != nil {
		latest = pkg.version()
		src := pkg.sourceText()
		switch row.source {
		case "":
			row.source = src
		case "lsp.ini":
			row.source = src + " · lsp.ini"
		}
	}
	if path, err := exec.LookPath(m.argv[0]); err == nil {
		if v := installedHere(l.state, path); v != "" {
			row.version = v // installed from the registry: its folder names the version exactly
		} else {
			row.version = displayVersion(installedVersion(path), latest)
		}
	}
	if newerVersion(row.version, latest) || (row.state == "missing" && latest != "") {
		row.latest = latest
	}
	if pkg != nil && l.has(featureLspProcesses) && l.isInstalling(pkg.Name) {
		row.state, row.errorT = "installing", ""
	}
}

// isInstalling says whether the page is installing or updating that registry package
func (l *lsp) isInstalling(name string) bool {
	l.rowsMu.Lock()
	defer l.rowsMu.Unlock()
	return l.installing[name]
}

// uniqueIDs makes the rows' ids differ (a found program may share a name with a row)
func uniqueIDs(rows []serverRow) {
	seen := map[string]bool{}
	for i := range rows {
		id := rows[i].id
		for n := 2; seen[id]; n++ {
			id = rows[i].id + "-" + strconv.Itoa(n)
		}
		seen[id] = true
		rows[i].id = id
	}
}
