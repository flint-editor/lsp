package main

// hover-links (flint-personal): the names in a hover's code that are defined somewhere else open
// another card in flint's hover card. A language server's hover is only text, so the places come
// from textDocument/definition: the hover's code is matched line by line against the source of the
// declaration it describes, and each name is looked up where it stands in that source. A name
// whose line is not in the source (a variable's inferred type) falls back to the hovered
// position's type definition, then to a symbol of that exact name in the workspace.
//
// With the feature agreed, the hover's text starts with lines flint reads and does not show:
//
//	<!--flint-hover
//	name Server
//	at LINE COL PATH
//	link K TOKEN WORD
//	-->
//
// "link K TOKEN WORD": the K-th whole word WORD in the text's code opens the card of TOKEN. flint
// then sends "0 hover-follow TOKEN" and the card is sent as "hover-card TOKEN LEN", in the same
// form.

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/flint-editor/extension-protocol/go/flintext"
)

const featureHoverLinks = "hover-links"

const (
	hoverLinksWait   = 400 * time.Millisecond // a hover waits this long for its links
	hoverCardWait    = 3 * time.Second
	hoverLinksMax    = 48 // names looked up for one card
	hoverSymbolsMax  = 6  // of them by a workspace symbol search
	hoverTokensKept  = 2048
	hoverSourceAfter = 60 // source lines past the code's own count searched first
)

// hoverTarget is where a link leads: a position a server knows.
type hoverTarget struct {
	server *server
	uri    string
	pos    lspPosition
	word   string
}

// hoverTokens names the targets handed to flint; the oldest are forgotten.
type hoverTokens struct {
	mu    sync.Mutex
	next  int
	by    map[string]hoverTarget
	order []string
}

func (h *hoverTokens) add(t hoverTarget) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.by == nil {
		h.by = map[string]hoverTarget{}
	}
	h.next++
	token := "h" + strconv.Itoa(h.next)
	h.by[token] = t
	h.order = append(h.order, token)
	if len(h.order) > hoverTokensKept {
		delete(h.by, h.order[0])
		h.order = h.order[1:]
	}
	return token
}

func (h *hoverTokens) get(token string) (hoverTarget, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, ok := h.by[token]
	return t, ok
}

var hoverTargets hoverTokens

// ---- the hover's code and its words

func isWordByte(c byte) bool {
	return c == '_' || c >= 0x80 || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// span is a word of a line: its bytes [start, end).
type span struct{ start, end int }

// wordsOf is the line's words as flint counts them: runs of letters, digits, "_" and bytes over 127.
func wordsOf(line string) []span {
	var out []span
	for i := 0; i < len(line); {
		if !isWordByte(line[i]) {
			i++
			continue
		}
		j := i
		for j < len(line) && isWordByte(line[j]) {
			j++
		}
		out = append(out, span{i, j})
		i = j
	}
	return out
}

// codeLines is the lines of the Markdown's fenced code blocks, in order.
func codeLines(md string) []string {
	var out []string
	fence := ""
	for _, line := range strings.Split(md, "\n") {
		t := strings.TrimLeft(line, " ")
		if fence == "" {
			if len(line)-len(t) <= 3 && (strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~")) {
				fence = t[:3]
			}
			continue
		}
		if strings.HasPrefix(t, fence) && strings.Trim(t, fence[:1]+" ") == "" {
			fence = ""
			continue
		}
		out = append(out, strings.ReplaceAll(line, "\t", "    "))
	}
	return out
}

// squeeze is a line with its runs of blanks as one space and none at its ends.
func squeeze(s string) string { return strings.Join(strings.Fields(s), " ") }

// hoverNoise is words that never name something to open; they are not looked up by name.
var hoverNoise = map[string]bool{}

func init() {
	for _, w := range strings.Fields("var func type struct interface const let fn def class pub public private protected static final void int string bool error return import package map chan mut impl trait enum extends implements function async await readonly export default new null nil true false self this in of is as for if else while where use mod crate super abstract override virtual inline extern unsigned signed long short char float double byte rune any never unknown undefined number boolean object") {
		hoverNoise[w] = true
	}
}

// candidate reports whether the word of the line could be a name to open: it starts like a name
// and is not a qualifier before a dot.
func candidate(line string, w span) bool {
	c := line[w.start]
	if c >= '0' && c <= '9' {
		return false
	}
	return w.end >= len(line) || line[w.end] != '.'
}

// matchLines pairs each line of the hover's code with a line of the source: the lines from the
// declaration on are tried first, then the whole file. -1 for a line that is not there.
func matchLines(code []string, src []string, from int) []int {
	out := make([]int, len(code))
	used := map[int]bool{}
	squeezed := make([]string, len(src))
	for i, s := range src {
		squeezed[i] = squeeze(s)
	}
	find := func(h string, lo, hi int) int {
		for i := lo; i < hi && i < len(src); i++ {
			if i < 0 || used[i] {
				continue
			}
			s := squeezed[i]
			if s == h || strings.HasPrefix(s, h) || len(h) >= 6 && strings.Contains(s, h) {
				return i
			}
		}
		return -1
	}
	for n, line := range code {
		out[n] = -1
		h := squeeze(line)
		if h == "" {
			continue
		}
		at := find(h, from, from+len(code)+hoverSourceAfter)
		if at < 0 {
			at = find(h, 0, len(src))
		}
		if at >= 0 {
			used[at] = true
			out[n] = at
		}
	}
	return out
}

// ---- asking the server

// firstLocation is the first place of a Location, Location[] or LocationLink[] answer.
func firstLocation(res json.RawMessage) (string, lspRange, bool) {
	if len(res) == 0 || string(res) == "null" {
		return "", lspRange{}, false
	}
	var locs []location
	if res[0] == '[' {
		json.Unmarshal(res, &locs)
	} else {
		var one location
		json.Unmarshal(res, &one)
		locs = []location{one}
	}
	for _, loc := range locs {
		uri, rg := loc.URI, loc.Range
		if uri == "" {
			uri = loc.TargetURI
			if loc.TargetSelectionRange != nil {
				rg = *loc.TargetSelectionRange
			}
		}
		if uri != "" {
			return uri, rg, true
		}
	}
	return "", lspRange{}, false
}

func posParams(uri string, pos lspPosition) map[string]any {
	return map[string]any{"textDocument": map[string]any{"uri": uri}, "position": pos}
}

func (l *lsp) placeOf(ctx context.Context, s *server, method, uri string, pos lspPosition) (string, lspRange, bool) {
	res, err := s.callContext(ctx, method, posParams(uri, pos))
	if err != nil {
		return "", lspRange{}, false
	}
	return firstLocation(res)
}

// sourceOf is a file's lines as flint has them (nil when it cannot be read).
func (l *lsp) sourceOf(uri string) ([]byte, string) {
	path := uriPath(uri)
	if !filepath.IsAbs(path) {
		return nil, ""
	}
	path = filepath.ToSlash(filepath.Clean(path))
	text, _, err := l.textOf(path)
	if err != nil {
		return nil, path
	}
	return text, path
}

// lineStart is the byte offset of the 0-based line in text, -1 past its end.
func lineStart(text []byte, line int) int {
	off := 0
	for n := 0; n < line; n++ {
		i := strings.IndexByte(string(text[off:]), '\n')
		if i < 0 {
			return -1
		}
		off += i + 1
	}
	return off
}

// wordAt is the word of text at an LSP position ("" when there is none).
func wordAt(text []byte, pos lspPosition) string {
	if text == nil {
		return ""
	}
	off := byteOffset(text, flintPos(text, pos))
	a, b := off, off
	for a > 0 && isWordByte(text[a-1]) {
		a--
	}
	for b < len(text) && isWordByte(text[b]) {
		b++
	}
	return string(text[a:b])
}

func samePlace(a string, ap lspPosition, b string, bp lspPosition) bool {
	return ap == bp && uriPath(a) == uriPath(b)
}

// builtin reports a place that documents the language itself, not something of the program.
func builtin(uri string) bool {
	return strings.HasSuffix(filepath.ToSlash(uriPath(uri)), "/builtin/builtin.go")
}

// hoverCard is what flint is told about a card besides its text.
type hoverCard struct {
	name  string
	path  string
	at    flintext.Pos
	links []string // "K TOKEN WORD"
}

// block is the card's lines as the text starts with them ("" for a card with nothing to say).
func (c hoverCard) block() string {
	if c.name == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("<!--flint-hover\n")
	b.WriteString("name " + strings.Join(strings.Fields(c.name), " ") + "\n")
	if c.path != "" && !strings.ContainsAny(c.path, "\r\n") {
		fmt.Fprintf(&b, "at %d %d %s\n", c.at.Line, c.at.Col, c.path)
	}
	for _, l := range c.links {
		b.WriteString("link " + l + "\n")
	}
	b.WriteString("-->\n")
	return b.String()
}

// describeCard works out a card for what the server says at uri and pos: its name, where it is
// declared, and the words of md's code that lead somewhere else.
func (l *lsp) describeCard(ctx context.Context, s *server, uri string, pos lspPosition, md, name string) hoverCard {
	var card hoverCard
	declURI, declAt := uri, pos
	if u, rg, ok := l.placeOf(ctx, s, "textDocument/definition", uri, pos); ok {
		declURI, declAt = u, rg.Start
	}
	src, path := l.sourceOf(declURI)
	card.name = name
	if w := wordAt(src, declAt); w != "" {
		card.name = w
	}
	if path != "" {
		card.path = path
		card.at = flintext.Pos{Line: declAt.Line + 1, Col: declAt.Character + 1}
		if src != nil {
			card.at = flintPos(src, declAt)
		}
	}
	code := codeLines(md)
	if len(code) == 0 {
		return card
	}

	// each word of the code: which one of its kind it is (flint's K), and where it stands in the source
	type use struct {
		word   string
		k      int
		at     lspPosition
		placed bool
	}
	var uses []use
	var srcLines []string
	if src != nil {
		srcLines = strings.Split(string(src), "\n")
	}
	lines := matchLines(code, srcLines, declAt.Line)
	seen := map[string]int{}
	for n, line := range code {
		var there []span
		var base int
		if lines[n] >= 0 {
			there = wordsOf(srcLines[lines[n]])
			base = lineStart(src, lines[n])
		}
		nth := map[string]int{}
		for _, w := range wordsOf(line) {
			word := line[w.start:w.end]
			seen[word]++
			nth[word]++
			if !candidate(line, w) {
				continue
			}
			u := use{word: word, k: seen[word]}
			// the same word, the same one of them on its line, in the source
			count := 0
			for _, sw := range there {
				if srcLines[lines[n]][sw.start:sw.end] != word {
					continue
				}
				if count++; count == nth[word] && base >= 0 {
					u.at, u.placed = lspPos(src, base+sw.start), true
					break
				}
			}
			uses = append(uses, u)
		}
	}

	// the places: one definition request for each distinct position, together
	type answer struct {
		uri string
		at  lspPosition
		ok  bool
	}
	asked := map[lspPosition]*answer{}
	var wg sync.WaitGroup
	for _, u := range uses {
		if !u.placed || asked[u.at] != nil || len(asked) >= hoverLinksMax {
			continue
		}
		a := &answer{}
		asked[u.at] = a
		wg.Add(1)
		go func(at lspPosition) {
			defer wg.Done()
			a.uri, a.at, a.ok = "", lspPosition{}, false
			if tu, rg, ok := l.placeOf(ctx, s, "textDocument/definition", declURI, at); ok {
				a.uri, a.at, a.ok = tu, rg.Start, true
			}
		}(u.at)
	}

	// words whose line is not in the source: the hovered position's type, then a symbol of that name
	byName := map[string]*answer{}
	var loose []string
	for _, u := range uses {
		if u.placed || u.word == card.name || hoverNoise[u.word] || len(u.word) < 2 || byName[u.word] != nil {
			continue
		}
		byName[u.word] = &answer{}
		loose = append(loose, u.word)
	}
	if len(loose) > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			left := loose
			if tu, rg, ok := l.placeOf(ctx, s, "textDocument/typeDefinition", uri, pos); ok {
				tsrc, _ := l.sourceOf(tu)
				if a := byName[wordAt(tsrc, rg.Start)]; a != nil {
					a.uri, a.at, a.ok = tu, rg.Start, true
				}
			}
			n := 0
			for _, word := range left {
				if byName[word].ok || n >= hoverSymbolsMax {
					continue
				}
				n++
				if tu, at, ok := l.symbolNamed(ctx, s, word); ok {
					a := byName[word]
					a.uri, a.at, a.ok = tu, at, true
				}
			}
		}()
	}
	wg.Wait()

	for _, u := range uses {
		var a *answer
		if u.placed {
			a = asked[u.at]
			if a == nil || !a.ok || samePlace(a.uri, a.at, declURI, u.at) {
				continue // nothing known, or the word is where it is declared
			}
		} else if a = byName[u.word]; a == nil || !a.ok {
			continue
		}
		if samePlace(a.uri, a.at, declURI, declAt) || builtin(a.uri) {
			continue // the card's own subject, or the language's documentation
		}
		token := hoverTargets.add(hoverTarget{server: s, uri: a.uri, pos: a.at, word: u.word})
		card.links = append(card.links, fmt.Sprintf("%d %s %s", u.k, token, u.word))
		if len(card.links) >= 64 {
			break
		}
	}
	return card
}

// symbolNamed is the one place the server's workspace symbols give a name exactly ("" for none
// or several).
func (l *lsp) symbolNamed(ctx context.Context, s *server, word string) (string, lspPosition, bool) {
	res, err := s.callContext(ctx, "workspace/symbol", map[string]any{"query": word})
	if err != nil || len(res) == 0 || res[0] != '[' {
		return "", lspPosition{}, false
	}
	var syms []struct {
		Name     string `json:"name"`
		Location struct {
			URI   string    `json:"uri"`
			Range *lspRange `json:"range"`
		} `json:"location"`
	}
	if json.Unmarshal(res, &syms) != nil {
		return "", lspPosition{}, false
	}
	uri, at, found := "", lspPosition{}, 0
	for _, sym := range syms {
		// "pkg.Name" and "Name" both name it
		name := sym.Name
		if i := strings.LastIndexAny(name, ".:"); i >= 0 {
			name = name[i+1:]
		}
		if name != word || sym.Location.URI == "" || sym.Location.Range == nil {
			continue
		}
		if found > 0 && samePlace(uri, at, sym.Location.URI, sym.Location.Range.Start) {
			continue
		}
		uri, at = sym.Location.URI, sym.Location.Range.Start
		found++
	}
	return uri, at, found == 1
}

// hoverLinked is a hover's Markdown with its card's lines before it, when the code names
// something that can be opened.
func (l *lsp) hoverLinked(ctx context.Context, s *server, uri string, pos lspPosition, md string) string {
	if !l.has(featureHoverLinks) || !l.has(featureMarkdown) {
		return md
	}
	ctx, cancel := context.WithTimeout(ctx, hoverLinksWait)
	defer cancel()
	card := l.describeCard(ctx, s, uri, pos, md, "")
	if len(card.links) == 0 {
		return md
	}
	return card.block() + md
}

// hoverFollowEvent takes "0 hover-follow TOKEN": the card of that link is sent as hover-card.
func (l *lsp) hoverFollowEvent(ev flintext.Event) bool {
	if ev.Name != "hover-follow" {
		return false
	}
	token := argOr(ev, 0)
	if t, ok := hoverTargets.get(token); ok && l.has(featureHoverLinks) {
		go l.hoverFollow(token, t)
	}
	return true
}

func (l *lsp) hoverFollow(token string, t hoverTarget) {
	if !ready(t.server) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), hoverCardWait)
	defer cancel()
	md := ""
	if res, err := t.server.callContext(ctx, "textDocument/hover", posParams(t.uri, t.pos)); err == nil && len(res) > 0 && string(res) != "null" {
		var h struct {
			Contents json.RawMessage `json:"contents"`
		}
		if json.Unmarshal(res, &h) == nil {
			md = strings.TrimSpace(markdownOf(h.Contents))
		}
	}
	if md == "" {
		md = l.sourceSnippet(t.uri, t.pos)
	}
	card := l.describeCard(ctx, t.server, t.uri, t.pos, md, t.word)
	if card.name == "" {
		card.name = t.word
	}
	body := []byte(card.block() + md)
	l.ext.Request("hover-card", body, token, strconv.Itoa(len(body)))
}

// sourceSnippet is the declaration's own lines as code, for a server that says nothing about a
// place it has not opened: from its line to the line that closes it, a dozen at most.
func (l *lsp) sourceSnippet(uri string, pos lspPosition) string {
	src, path := l.sourceOf(uri)
	if src == nil {
		return ""
	}
	lines := strings.Split(string(src), "\n")
	if pos.Line >= len(lines) {
		return ""
	}
	var out []string
	depth := 0
	for i := pos.Line; i < len(lines) && len(out) < 12; i++ {
		line := lines[i]
		out = append(out, line)
		depth += strings.Count(line, "{") + strings.Count(line, "(") - strings.Count(line, "}") - strings.Count(line, ")")
		if depth <= 0 {
			break
		}
	}
	return "```" + strings.TrimPrefix(filepath.Ext(path), ".") + "\n" + strings.Join(out, "\n") + "\n```"
}
