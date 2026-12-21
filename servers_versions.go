package main

// Versions for the Language Servers page: what an installed server says with --version (gopls with
// "version"), kept per program file until it changes, and whether the registry's version is newer.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var versionArgs = map[string][]string{
	"gopls": {"version"},
}

var (
	semverRE = regexp.MustCompile(`v?\d+(\.\d+)+([-+][0-9A-Za-z.\-+]*)?`)
	dateRE   = regexp.MustCompile(`\d{4}-\d{2}-\d{2}`)
)

type versionKey struct {
	path  string
	size  int64
	mtime time.Time
}

var (
	versionMu    sync.Mutex
	versionCache = map[versionKey]string{}
)

// installedVersion is the first line of what the program at path prints for its version, or ""
// when it says nothing in 3 seconds. The answer is kept until the file changes.
func installedVersion(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	key := versionKey{path, st.Size(), st.ModTime()}
	versionMu.Lock()
	v, ok := versionCache[key]
	versionMu.Unlock()
	if ok {
		return v
	}
	args := versionArgs[baseName(path)]
	if args == nil {
		args = []string{"--version"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, path, args...).Output()
	v = firstLine(string(out))
	if !semverRE.MatchString(v) && !dateRE.MatchString(v) {
		v = ""
	}
	versionMu.Lock()
	versionCache[key] = v
	versionMu.Unlock()
	return v
}

func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

func baseName(path string) string {
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		path = path[i+1:]
	}
	return strings.TrimSuffix(path, ".exe")
}

// displayVersion is the version in a --version line: the date when the registry counts in dates
// (rust-analyzer), else the first dotted number
func displayVersion(raw, latest string) string {
	if dateRE.MatchString(latest) && !semverRE.MatchString(strings.TrimPrefix(latest, "v")) {
		if d := dateRE.FindString(raw); d != "" {
			return d
		}
	}
	if v := semverRE.FindString(raw); v != "" {
		return v
	}
	return dateRE.FindString(raw)
}

// installedHere is the VERSION of a program under STATE/servers/NAME/VERSION/, or ""
func installedHere(state, path string) string {
	if state == "" {
		return ""
	}
	rel, err := filepath.Rel(filepath.Join(state, "servers"), path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return ""
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) < 3 {
		return ""
	}
	return parts[1]
}

// registryVersion is a registry version without its package prefix ("gopls/v0.17.1" is "v0.17.1")
func registryVersion(v string) string {
	if i := strings.LastIndexByte(v, '/'); i >= 0 {
		v = v[i+1:]
	}
	return v
}

// newerVersion says whether latest is newer than installed. Dates compare as dates, numbers part by
// part; anything else, or two versions of different kinds, is not called newer.
func newerVersion(installed, latest string) bool {
	installed, latest = registryVersion(installed), registryVersion(latest)
	if installed == "" || latest == "" {
		return false
	}
	li, ld := dateRE.FindString(latest), dateRE.FindString(installed)
	if li != "" && li == latest {
		// a build is often dated a day or two before its release's tag (rust-analyzer)
		a, errA := time.Parse("2006-01-02", ld)
		b, errB := time.Parse("2006-01-02", li)
		return errA == nil && errB == nil && b.Sub(a) > 48*time.Hour
	}
	a, okA := versionParts(installed)
	b, okB := versionParts(latest)
	if !okA || !okB {
		return false
	}
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return y > x
		}
	}
	// 1.2.0-alpha before 1.2.0
	return strings.ContainsAny(installed, "-") && !strings.ContainsAny(latest, "-")
}

func versionParts(v string) ([]int, bool) {
	m := semverRE.FindString(v)
	if m == "" {
		return nil, false
	}
	m = strings.TrimPrefix(m, "v")
	if i := strings.IndexAny(m, "-+"); i >= 0 {
		m = m[:i]
	}
	var parts []int
	for _, p := range strings.Split(m, ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		parts = append(parts, n)
	}
	return parts, true
}
