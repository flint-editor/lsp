package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/flint-editor/extension-protocol/go/flintext"
)

func TestCodeLinesAreTheFencedBlocks(t *testing.T) {
	md := "```go\ntype Config struct {\n\tTLS *TLSOptions\n}\n```\n\n---\n\nConfig is `not code`.\n\n~~~\nfunc (c *Config) Close()\n~~~\n"
	want := []string{"type Config struct {", "    TLS *TLSOptions", "}", "func (c *Config) Close()"}
	if got := codeLines(md); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestWordsAreCountedAsFlintCountsThem(t *testing.T) {
	line := "Opts map[string]Option // naïve_1"
	var got []string
	for _, w := range wordsOf(line) {
		got = append(got, line[w.start:w.end])
	}
	want := []string{"Opts", "map", "string", "Option", "naïve_1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestAQualifierAndANumberAreNotCandidates(t *testing.T) {
	line := "started time.Time 42"
	ws := wordsOf(line)
	got := []bool{candidate(line, ws[0]), candidate(line, ws[1]), candidate(line, ws[2]), candidate(line, ws[3])}
	if want := []bool{true, false, true, false}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestCodeIsMatchedToTheDeclarationsLines(t *testing.T) {
	src := strings.Split("package p\n\ntype A struct {\n\tB *B\n}\n\n// Config is it.\ntype Config struct {\n\tAddr string\n\tTLS  *TLSOptions // how\n\tB    *B\n}\n", "\n")
	// the server's text: a size comment the source does not have, blanks of its own
	code := []string{"type Config struct { // size=32 (0x20)", "    Addr string", "    TLS *TLSOptions", "    B   *B", "}", "func (c *Config) Missing()"}
	got := matchLines(code, src, 7)
	if want := []int{-1, 8, 9, 10, 11, -1}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestACardsLines(t *testing.T) {
	c := hoverCard{name: "Config", path: "/p/config.go", at: flintext.Pos{Line: 8, Col: 6}, links: []string{"1 h7 TLSOptions"}}
	want := "<!--flint-hover\nname Config\nat 8 6 /p/config.go\nlink 1 h7 TLSOptions\n-->\n"
	if got := c.block(); got != want {
		t.Fatalf("got %q", got)
	}
	if got := (hoverCard{}).block(); got != "" {
		t.Fatalf("a card with no name says %q", got)
	}
}

func TestTokensAreForgottenOldestFirst(t *testing.T) {
	var h hoverTokens
	first := h.add(hoverTarget{word: "a"})
	for i := 0; i < hoverTokensKept; i++ {
		h.add(hoverTarget{word: "b"})
	}
	if _, ok := h.get(first); ok {
		t.Fatal("the oldest token is still known")
	}
	if last, ok := h.get("h" + "2049"); !ok || last.word != "b" {
		t.Fatal("the newest token is not known")
	}
}
