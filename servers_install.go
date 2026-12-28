package main

// Installing and updating servers from the registry's recipes, into the state folder
// (servers/NAME/VERSION), where the sandbox lets the extension write. A GitHub release archive is
// downloaded and unpacked here; go, cargo, npm and pip installs run those tools with their target in
// that folder. The command lsp.ini gets is the installed program, which bin/NAME names.
//
// The versions come from a registry release a week old (registry.go). What they pull in is held to
// the same week where the tool allows: npm resolves dependencies as of a week ago (--before), cargo
// uses the crate's own lockfile (--locked), pip takes files uploaded a week ago when it can
// (--uploaded-prior-to), and go install checks modules against the Go checksum database. A GitHub
// release file is checked against the SHA-256 GitHub lists for it, when it lists one.

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const assetLimit = 512 << 20

// masonTargets are the registry's names for this system, the most specific first
func masonTargets() []string {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "darwin/arm64":
		return []string{"darwin_arm64"}
	case "darwin/amd64":
		return []string{"darwin_x64"}
	case "linux/amd64":
		return []string{"linux_x64_gnu", "linux_x64"}
	case "linux/arm64":
		return []string{"linux_arm64_gnu", "linux_arm64"}
	case "windows/amd64":
		return []string{"win_x64"}
	}
	return nil
}

// pickAsset is the package's GitHub asset for this system
func pickAsset(raw json.RawMessage, targets []string) (masonAsset, error) {
	var assets []masonAsset
	if len(raw) == 0 || json.Unmarshal(raw, &assets) != nil {
		var one masonAsset
		if len(raw) == 0 || json.Unmarshal(raw, &one) != nil {
			return masonAsset{}, errors.New("the registry names no file to download")
		}
		assets = []masonAsset{one}
	}
	for _, want := range targets {
		for _, a := range assets {
			var list []string
			var single string
			if json.Unmarshal(a.Target, &single) == nil {
				list = []string{single}
			} else {
				json.Unmarshal(a.Target, &list)
			}
			for _, t := range list {
				if t == want {
					return a, nil
				}
			}
		}
	}
	return masonAsset{}, fmt.Errorf("no release file for %s/%s", runtime.GOOS, runtime.GOARCH)
}

// installPlan is what installing a package does, worked out before anything runs
type installPlan struct {
	cutoff  time.Time // nothing newer than this is taken (a week ago)
	ghRepo  string    // github: OWNER/REPO, for the file's digest
	pkg     *masonPackage
	program string // the bin name the server runs as
	version string
	dir     string // servers/NAME/VERSION
	url     string // github: the file to download
	file    string //   its name, and the folder it unpacks into
	into    string
	binRel  string // the program, relative to dir
	command []string
	env     []string
}

func templ(s, version string, a masonAsset) string {
	// the asset's own fields first: they may hold {{version}} themselves
	s = strings.ReplaceAll(s, "{{source.asset.file}}", a.File)
	s = strings.ReplaceAll(s, "{{source.asset.bin}}", a.Bin)
	s = strings.ReplaceAll(s, "{{version}}", version)
	s = strings.ReplaceAll(s, "{{ version }}", version)
	return s
}

// planInstall works out how to install pkg for the program (one of its bin names)
func planInstall(state string, pkg *masonPackage, program string) (*installPlan, error) {
	p, ok := parsePurl(pkg.Source.ID)
	if !ok {
		return nil, fmt.Errorf("%s: the registry's source cannot be read", pkg.Name)
	}
	binSpec, ok := pkg.Bin[program]
	if !ok {
		return nil, fmt.Errorf("%s does not install %s", pkg.Name, program)
	}
	pl := &installPlan{pkg: pkg, program: program, version: p.version, cutoff: time.Now().Add(-releaseDelay)}
	pl.dir = filepath.Join(installRoot(state), pkg.Name, strings.ReplaceAll(p.version, "/", "_"))
	if p.qualifiers != "" && p.kind != "github" {
		return nil, fmt.Errorf("%s: installs from %s are not supported", pkg.Name, p.qualifiers)
	}
	switch p.kind {
	case "github":
		a, err := pickAsset(pkg.Source.Asset, masonTargets())
		if err != nil {
			return nil, fmt.Errorf("%s: %w", pkg.Name, err)
		}
		file := templ(a.File, p.version, a)
		if i := strings.IndexByte(file, ':'); i >= 0 {
			file, pl.into = file[:i], file[i+1:]
		}
		pl.file = file
		pl.url = "https://github.com/" + p.path + "/releases/download/" + p.version + "/" + file
		pl.ghRepo = p.path
		bin := templ(binSpec, p.version, a)
		bin = strings.TrimPrefix(bin, "exec:")
		if bin == "" || strings.Contains(bin, ":") {
			return nil, fmt.Errorf("%s: the program %q cannot be found in its release", pkg.Name, binSpec)
		}
		if strings.HasSuffix(file, ".gz") && !strings.HasSuffix(file, ".tar.gz") {
			bin = program // one file, unpacked under the program's name
		}
		pl.binRel = bin
	case "golang":
		pl.command = []string{"go", "install", p.path + "@" + p.version}
		pl.env = []string{"GOBIN=" + filepath.Join(pl.dir, "bin")}
		pl.binRel = filepath.Join("bin", program)
	case "cargo":
		pl.command = []string{"cargo", "install", "--locked", "--root", pl.dir, "--version", p.version, p.path}
		pl.binRel = filepath.Join("bin", program)
	case "npm":
		pl.command = append([]string{"npm", "install", "--prefix", pl.dir, "--no-fund", "--no-audit",
			"--before=" + pl.cutoff.UTC().Format(time.RFC3339), p.path + "@" + p.version}, pkg.Source.ExtraPackages...)
		pl.binRel = filepath.Join("node_modules", ".bin", program)
	case "pypi":
		pl.binRel = filepath.Join("venv", "bin", program)
	default:
		return nil, fmt.Errorf("%s: %s packages cannot be installed yet", pkg.Name, p.kind)
	}
	if runtime.GOOS == "windows" && !strings.HasSuffix(pl.binRel, ".exe") && p.kind != "npm" {
		pl.binRel += ".exe"
	}
	return pl, nil
}

// run does the plan and returns the installed program's path
func (pl *installPlan) run(ctx context.Context, client *http.Client) (string, error) {
	if err := os.MkdirAll(pl.dir, 0700); err != nil {
		return "", err
	}
	p, _ := parsePurl(pl.pkg.Source.ID)
	switch {
	case pl.url != "":
		data, err := download(client, pl.url, assetLimit)
		if err != nil {
			return "", err
		}
		if digest := releaseDigest(client, pl.ghRepo, pl.version, pl.file); digest != "" {
			if err := checkDigest(data, digest); err != nil {
				return "", fmt.Errorf("%s does not match the SHA-256 GitHub lists for it", pl.file)
			}
		}
		if err := unpack(data, pl.file, filepath.Join(pl.dir, pl.into), pl.program); err != nil {
			return "", fmt.Errorf("%s: %w", pl.file, err)
		}
	case p.kind == "pypi":
		venv := filepath.Join(pl.dir, "venv")
		if err := runTool(ctx, nil, "python3", "-m", "venv", venv); err != nil {
			return "", err
		}
		spec := p.path + "==" + p.version
		if p.subpath != "" {
			spec = p.path + "[" + p.subpath + "]==" + p.version
		}
		py := filepath.Join(venv, "bin", "python3")
		args := []string{"-m", "pip", "install", "--quiet"}
		if pipHasUploadCutoff(ctx, py) {
			args = append(args, "--uploaded-prior-to="+pl.cutoff.UTC().Format(time.RFC3339))
		}
		if err := runTool(ctx, nil, py, append(args, spec)...); err != nil {
			return "", err
		}
	default:
		if err := runTool(ctx, pl.env, pl.command[0], pl.command[1:]...); err != nil {
			return "", err
		}
	}
	bin := filepath.Join(pl.dir, pl.binRel)
	if _, err := os.Stat(bin); err != nil {
		return "", fmt.Errorf("installed, but %s is not there", pl.binRel)
	}
	os.Chmod(bin, 0755)
	return bin, nil
}

// releaseDigest is the "sha256:HEX" GitHub lists for a release file, or "" when it lists none or
// cannot be asked
func releaseDigest(client *http.Client, repo, tag, file string) string {
	data, err := download(client, githubAPI+"/repos/"+repo+"/releases/tags/"+tag, 8<<20)
	if err != nil {
		return ""
	}
	var rel ghRelease
	if json.Unmarshal(data, &rel) != nil {
		return ""
	}
	for _, a := range rel.Assets {
		if a.Name == file {
			return a.Digest
		}
	}
	return ""
}

var githubAPI = "https://api.github.com"

// pipHasUploadCutoff says whether the venv's pip takes --uploaded-prior-to
func pipHasUploadCutoff(ctx context.Context, python string) bool {
	out, _ := exec.CommandContext(ctx, python, "-m", "pip", "install", "--help").Output()
	return bytes.Contains(out, []byte("--uploaded-prior-to"))
}

func runTool(ctx context.Context, env []string, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(out.String())
		if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
			msg = msg[i+1:]
		}
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%s: %s", baseName(name), msg)
	}
	return nil
}

// unpack puts a downloaded file into dir: a zip or a tar.gz unpacked, a .gz as the program, any
// other file as it is
func unpack(data []byte, file, dir, program string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	switch {
	case strings.HasSuffix(file, ".zip") || strings.HasSuffix(file, ".vsix"):
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return err
		}
		for _, f := range zr.File {
			if err := writeEntry(dir, f.Name, f.Mode(), f.FileInfo().IsDir(), func() (io.ReadCloser, error) { return f.Open() }); err != nil {
				return err
			}
		}
		return nil
	case strings.HasSuffix(file, ".tar.gz") || strings.HasSuffix(file, ".tgz"):
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return err
		}
		tr := tar.NewReader(gz)
		for {
			h, err := tr.Next()
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			switch h.Typeflag {
			case tar.TypeDir, tar.TypeReg:
				err = writeEntry(dir, h.Name, h.FileInfo().Mode(), h.Typeflag == tar.TypeDir, func() (io.ReadCloser, error) { return io.NopCloser(tr), nil })
			case tar.TypeSymlink:
				err = writeLink(dir, h.Name, h.Linkname)
			}
			if err != nil {
				return err
			}
		}
	case strings.HasSuffix(file, ".gz"):
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return err
		}
		return writeEntry(dir, program, 0755, false, func() (io.ReadCloser, error) { return io.NopCloser(gz), nil })
	case strings.HasSuffix(file, ".xz") || strings.HasSuffix(file, ".bz2") || strings.HasSuffix(file, ".7z"):
		return errors.New("this kind of archive cannot be unpacked yet")
	default:
		return os.WriteFile(filepath.Join(dir, filepath.Base(file)), data, 0755)
	}
}

// inside is the path of name under dir, or "" when it would leave it
func inside(dir, name string) string {
	p := filepath.Join(dir, filepath.FromSlash(name))
	rel, err := filepath.Rel(dir, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return p
}

func writeEntry(dir, name string, mode os.FileMode, isDir bool, open func() (io.ReadCloser, error)) error {
	p := inside(dir, name)
	if p == "" {
		return fmt.Errorf("%s leaves the folder", name)
	}
	if isDir {
		return os.MkdirAll(p, 0755)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		return err
	}
	rc, err := open()
	if err != nil {
		return err
	}
	defer rc.Close()
	perm := mode.Perm() | 0600
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, io.LimitReader(rc, assetLimit))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func writeLink(dir, name, target string) error {
	p := inside(dir, name)
	if p == "" || filepath.IsAbs(target) || inside(dir, filepath.Join(filepath.Dir(name), target)) == "" {
		return fmt.Errorf("%s links outside the folder", name)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		return err
	}
	os.Remove(p)
	return os.Symlink(target, p)
}
