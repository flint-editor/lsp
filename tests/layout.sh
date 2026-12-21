#!/bin/sh
# Copies the files the extension ships into DEST, the folder flint installs (protocol section 1):
# everything at the top of this repository except the development and build files listed below.
# That is extension.ini, README.md, LICENSE, the icon, and whatever the manifest names or flint
# reads from the folder: themes/, syntax/, icons/ ([icons]), icon-themes/, debugger templates
# and adapters, scripts/ (a runtime's script), anything else you add. The program is not copied:
# the caller builds it into DEST/bin. Names starting with a dot are never copied (flint skips
# them, and .flint-install is flint's own). A link fails: flint refuses an archive that holds one.
# usage: sh tests/layout.sh DEST (tests/run.sh, tests/check.sh and the release workflow use it)
set -e
dest=$1
[ -n "$dest" ] || { echo "usage: tests/layout.sh DEST" >&2; exit 2; }
mkdir -p "$dest"
dest=$(cd "$dest" && pwd)
cd "$(dirname "$0")/.."
for f in *; do
    case $f in
        # development and build: the tests, notes for agents, the program (built fresh), archives
        tests | AGENTS.md | CLAUDE.md | bin | dist) continue ;;
        # the Go source and module; add the folders of your own packages here
        *.go | go.mod | go.sum | go.work | go.work.sum | internal | cmd | pkg) continue ;;
    esac
    cp -R "$f" "$dest/"
done
links=$(find "$dest" -type l)
if [ -n "$links" ]; then
    echo "flint refuses an extension archive with links; copy the files instead:" >&2
    echo "$links" >&2
    exit 1
fi
