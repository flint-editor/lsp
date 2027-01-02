package main

// The page's Browse list (lsp-catalog): the registry's language servers for the languages this
// extension serves, each available, installed, or unsupported with the reason (no file for this
// system, an archive it cannot unpack, or a program flint's sandbox would not let it start).

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type catalogEntry struct {
	state                                    string // available installed unsupported
	name, desc, langs, source, version, note string
}

// allowedPrograms are the programs the manifest's run list names for servers: the defaults and the
// alternatives (runlist_test.go keeps the list and these in step)
func allowedPrograms() map[string]bool {
	out := map[string]bool{}
	for _, argv := range servers {
		out[baseName(argv[0])] = true
	}
	for _, alts := range alternatives {
		for _, argv := range alts {
			out[baseName(argv[0])] = true
		}
	}
	for prog := range catalogCommands {
		out[prog] = true
	}
	return out
}

// ourLanguage is flint's name for a registry language this extension serves, or ""
func ourLanguage(lang string) string {
	for ours := range languageIDs {
		if strings.EqualFold(ours, lang) {
			return ours
		}
	}
	return ""
}

// catalogLanguages are the package's languages this extension serves, in flint's names
func catalogLanguages(p *masonPackage) []string {
	var out []string
	for _, l := range p.Languages {
		if ours := ourLanguage(l); ours != "" {
			out = append(out, ours)
		}
	}
	sort.Strings(out)
	return out
}

// catalogProgram is the bin of the package the extension would run: one the run list names, else
// the first
func catalogProgram(p *masonPackage, allowed map[string]bool) (string, bool) {
	var names []string
	for bin := range p.Bin {
		names = append(names, bin)
	}
	sort.Strings(names)
	for _, n := range names {
		if allowed[n] {
			return n, true
		}
	}
	if len(names) > 0 {
		return names[0], false
	}
	return "", false
}

// buildCatalog lists the registry's LSP packages for our languages, by name
func buildCatalog(state string, pkgs []masonPackage, inUse map[string]bool) []catalogEntry {
	allowed := allowedPrograms()
	var out []catalogEntry
	for i := range pkgs {
		p := &pkgs[i]
		if !hasCategory(p, "LSP") {
			continue
		}
		langs := catalogLanguages(p)
		if len(langs) == 0 {
			continue
		}
		e := catalogEntry{state: "available", name: p.Name, desc: p.Description, langs: strings.Join(langs, ", "),
			source: p.sourceText(), version: p.version()}
		prog, ok := catalogProgram(p, allowed)
		switch {
		case inUse[prog]:
			e.state = "installed"
		case !ok:
			e.state, e.note = "unsupported", "flint does not know how to start "+prog+" yet"
		default:
			if _, err := planInstall(state, p, prog); err != nil {
				e.state, e.note = "unsupported", err.Error()
			}
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

// encodeCatalog is lsp-catalog's body: N TAG_LEN LF, the tag, then per entry STATE and the six
// lengths, LF, and the strings
func encodeCatalog(tag string, entries []catalogEntry) []byte {
	if len(entries) > 1024 {
		entries = entries[:1024]
	}
	tag = oneLine(tag)
	var b bytes.Buffer
	b.WriteString(strconv.Itoa(len(entries)) + " " + strconv.Itoa(len(tag)) + "\n" + tag)
	for _, e := range entries {
		fields := []string{idWord(e.name), oneLine(e.desc), oneLine(e.langs), oneLine(e.source), oneLine(e.version), oneLine(e.note)}
		b.WriteString(e.state)
		for _, f := range fields {
			b.WriteByte(' ')
			b.WriteString(strconv.Itoa(len(f)))
		}
		b.WriteByte('\n')
		for _, f := range fields {
			b.WriteString(f)
		}
	}
	return b.Bytes()
}

// catalogTag says which registry release the catalog is: "mason-registry TAG" or just the name
func catalogTag(state string) string {
	data, _ := os.ReadFile(filepath.Join(state, registryFile+".release"))
	if tag := firstLine(string(data)); tag != "" {
		return "mason-registry " + tag
	}
	return "mason-registry"
}

// catalogBody is the catalog as it stands, or nil before the registry is loaded
func (l *lsp) catalogBody(inUse map[string]bool) []byte {
	if l.reg == nil {
		return nil
	}
	l.reg.mu.Lock()
	pkgs := l.reg.packages
	l.reg.mu.Unlock()
	if len(pkgs) == 0 {
		return nil
	}
	return encodeCatalog(catalogTag(l.state), buildCatalog(l.state, pkgs, inUse))
}

// catalogMeta is what installing a catalog entry needs, as a row would give it
func (l *lsp) catalogMeta(name string) (rowMeta, bool) {
	if l.reg == nil {
		return rowMeta{}, false
	}
	p := l.reg.named(name)
	if p == nil {
		return rowMeta{}, false
	}
	langs := catalogLanguages(p)
	prog, ok := catalogProgram(p, allowedPrograms())
	if !ok || len(langs) == 0 {
		return rowMeta{}, false
	}
	argv := []string{prog}
	if cmd := catalogCommands[prog]; len(cmd) > 0 {
		argv = cmd
	}
	for _, lang := range langs {
		if d := servers[lang]; len(d) > 0 && baseName(d[0]) == prog {
			argv = d
		}
		for _, alt := range alternatives[lang] {
			if alt[0] == prog {
				argv = alt
			}
		}
	}
	return rowMeta{langs: langs, argv: argv, program: prog, pkgName: p.Name, extra: besideServers[prog]}, true
}
