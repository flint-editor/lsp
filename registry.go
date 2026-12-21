package main

// The catalog of language servers: mason-org/mason-registry's packages, kept in the state folder and
// looked for again once a day. Against supply-chain attacks it is never the newest release but the
// newest one published at least a week ago (releaseDelay): every version it names was out a week
// before, and so was every recipe. Its registry.json.zip must match the digest GitHub lists for it.
// A server the extension runs is matched to a package by its program (the package's bin names).

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	registryURL   = "https://api.github.com/repos/mason-org/mason-registry/releases"
	releaseDelay  = 7 * 24 * time.Hour
	releasePages  = 10 // of 100 releases: the registry publishes many a day
	registryFile  = "mason-registry.json"
	registryAge   = 24 * time.Hour
	registryRetry = time.Hour // after a failed fetch
	registryLimit = 32 << 20
)

type masonAsset struct {
	Target json.RawMessage `json:"target"` // a target or a list of them
	File   string          `json:"file"`
	Bin    string          `json:"bin"`
}

type masonPackage struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Homepage    string            `json:"homepage"`
	Languages   []string          `json:"languages"`
	Categories  []string          `json:"categories"`
	Bin         map[string]string `json:"bin"`
	Source      struct {
		ID            string          `json:"id"`
		Asset         json.RawMessage `json:"asset"`
		ExtraPackages []string        `json:"extra_packages"`
	} `json:"source"`
}

// purl is a package URL: pkg:KIND/PATH@VERSION, qualifiers after ? and a subpath after #
type purl struct {
	kind, path, version, qualifiers, subpath string
}

func parsePurl(id string) (purl, bool) {
	var p purl
	rest, ok := strings.CutPrefix(id, "pkg:")
	if !ok {
		return p, false
	}
	if i := strings.IndexByte(rest, '#'); i >= 0 {
		rest, p.subpath = rest[:i], rest[i+1:]
	}
	if i := strings.IndexByte(rest, '?'); i >= 0 {
		rest, p.qualifiers = rest[:i], rest[i+1:]
	}
	kind, rest, ok := strings.Cut(rest, "/")
	if !ok {
		return p, false
	}
	p.kind = kind
	at := strings.LastIndexByte(rest, '@')
	if at <= 0 {
		return p, false
	}
	p.path, p.version = strings.ReplaceAll(rest[:at], "%40", "@"), rest[at+1:]
	return p, p.path != "" && p.version != ""
}

// version is the package's newest version, without a package prefix
func (m *masonPackage) version() string {
	p, ok := parsePurl(m.Source.ID)
	if !ok {
		return ""
	}
	return registryVersion(p.version)
}

// sourceText is where the page says the package comes from
func (m *masonPackage) sourceText() string {
	p, ok := parsePurl(m.Source.ID)
	if !ok {
		return ""
	}
	switch p.kind {
	case "github":
		return p.path + " · GitHub release"
	case "golang":
		return p.path + " · go install"
	case "npm":
		return p.path + " · npm"
	case "pypi":
		return p.path + " · pip"
	case "cargo":
		return p.path + " · cargo"
	}
	return p.path + " · " + p.kind
}

type registry struct {
	mu       sync.Mutex
	packages []masonPackage
	byBin    map[string]*masonPackage
	byName   map[string]*masonPackage
	fetched  time.Time
	err      error
}

func (r *registry) set(pkgs []masonPackage, at time.Time) {
	byBin := map[string]*masonPackage{}
	byName := map[string]*masonPackage{}
	for i := range pkgs {
		p := &pkgs[i]
		byName[p.Name] = p
		lspPkg := false
		for _, c := range p.Categories {
			lspPkg = lspPkg || c == "LSP"
		}
		for bin := range p.Bin {
			if old, ok := byBin[bin]; !ok || (lspPkg && !hasCategory(old, "LSP")) {
				byBin[bin] = p
			}
		}
	}
	r.mu.Lock()
	r.packages, r.byBin, r.byName, r.fetched, r.err = pkgs, byBin, byName, at, nil
	r.mu.Unlock()
}

func hasCategory(p *masonPackage, c string) bool {
	for _, x := range p.Categories {
		if x == c {
			return true
		}
	}
	return false
}

// forProgram is the package whose bin names the program, or nil
func (r *registry) forProgram(program string) *masonPackage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.byBin[baseName(program)]
}

func (r *registry) named(name string) *masonPackage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.byName[name]
}

func decodeRegistry(data []byte) ([]masonPackage, error) {
	var pkgs []masonPackage
	if err := json.Unmarshal(data, &pkgs); err != nil {
		return nil, fmt.Errorf("the registry cannot be read: %w", err)
	}
	if len(pkgs) == 0 {
		return nil, errors.New("the registry is empty")
	}
	return pkgs, nil
}

// load reads the copy in the state folder; fresh says it is less than a day old
func (r *registry) load(state string) (fresh bool) {
	path := filepath.Join(state, registryFile)
	st, err := os.Stat(path)
	if err != nil {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	pkgs, err := decodeRegistry(data)
	if err != nil {
		return false
	}
	r.set(pkgs, st.ModTime())
	return time.Since(st.ModTime()) < registryAge
}

type ghAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Digest string `json:"digest"`
}

type ghRelease struct {
	Tag        string    `json:"tag_name"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	Published  time.Time `json:"published_at"`
	Assets     []ghAsset `json:"assets"`
}

// settledRelease is the newest release published before cutoff that has registry.json.zip
func settledRelease(client *http.Client, api string, cutoff time.Time) (ghRelease, ghAsset, error) {
	for page := 1; page <= releasePages; page++ {
		data, err := download(client, fmt.Sprintf("%s?per_page=100&page=%d", api, page), 8<<20)
		if err != nil {
			return ghRelease{}, ghAsset{}, err
		}
		var rels []ghRelease
		if err := json.Unmarshal(data, &rels); err != nil {
			return ghRelease{}, ghAsset{}, fmt.Errorf("the registry's releases cannot be read: %w", err)
		}
		for _, rel := range rels {
			if rel.Draft || rel.Prerelease || rel.Published.After(cutoff) {
				continue
			}
			for _, a := range rel.Assets {
				if a.Name == "registry.json.zip" {
					return rel, a, nil
				}
			}
		}
		if len(rels) < 100 {
			break
		}
	}
	return ghRelease{}, ghAsset{}, errors.New("no registry release is a week old")
}

// fetch takes the newest registry release at least a week old and keeps it in the state folder
func (r *registry) fetch(state string, client *http.Client, api string) error {
	rel, asset, err := settledRelease(client, api, time.Now().Add(-releaseDelay))
	var data []byte
	if err == nil {
		data, err = download(client, asset.URL, registryLimit)
	}
	if err == nil {
		err = checkDigest(data, asset.Digest)
	}
	if err == nil {
		data, err = unzipOne(data, "registry.json")
	}
	var pkgs []masonPackage
	if err == nil {
		pkgs, err = decodeRegistry(data)
	}
	if err != nil {
		r.mu.Lock()
		r.err = err
		r.mu.Unlock()
		return err
	}
	tmp := filepath.Join(state, registryFile+".tmp")
	if err := os.WriteFile(tmp, data, 0600); err == nil {
		os.Rename(tmp, filepath.Join(state, registryFile))
	}
	os.WriteFile(filepath.Join(state, registryFile+".release"), []byte(rel.Tag+"\n"+rel.Published.Format(time.RFC3339)+"\n"), 0600)
	r.set(pkgs, time.Now())
	return nil
}

// checkDigest compares data with GitHub's "sha256:HEX" for it; a file without one is refused
func checkDigest(data []byte, digest string) error {
	want, ok := strings.CutPrefix(digest, "sha256:")
	if !ok {
		return errors.New("GitHub lists no SHA-256 for the registry")
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != strings.ToLower(want) {
		return errors.New("the registry download does not match its SHA-256")
	}
	return nil
}

func download(client *http.Client, url string, limit int64) ([]byte, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s: more than %d MB", url, limit>>20)
	}
	return data, nil
}

func unzipOne(data []byte, name string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return io.ReadAll(io.LimitReader(rc, registryLimit))
	}
	return nil, fmt.Errorf("%s is not in the archive", name)
}

// startRegistry loads the kept copy and fetches a new one when it is a day old, then once a day
func (l *lsp) startRegistry() {
	if l.reg == nil {
		l.reg = &registry{}
	}
	fresh := l.reg.load(l.state)
	go func() {
		client := &http.Client{Timeout: 60 * time.Second}
		for {
			wait := registryAge
			if !fresh {
				if l.reg.fetch(l.state, client, registryURL) == nil {
					l.serversChanged()
				} else {
					wait = registryRetry // offline, or GitHub's 60 calls an hour are spent
				}
			}
			fresh = false
			select {
			case <-time.After(wait):
			case <-l.registryStop():
				return
			}
		}
	}()
}

func (l *lsp) registryStop() <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.regDone == nil {
		l.regDone = make(chan struct{})
	}
	return l.regDone
}

// stopRegistry ends the daily fetch
func (l *lsp) stopRegistry() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.regDone == nil {
		l.regDone = make(chan struct{})
	}
	select {
	case <-l.regDone:
	default:
		close(l.regDone)
	}
}
