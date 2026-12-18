#!/bin/bash
# Only ship the source inputs. Exclude local settings, generated assets, caches
# and any other files developers may have next to the working tree.
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p build dist
work="$(mktemp -d "$PWD/build/src.XXXXXX")"
trap 'rm -rf "$work"' EXIT
root="$work/BQShell"
export COPYFILE_DISABLE=1
for file in .gitignore Makefile README.md go.mod go.sum main.go \
    internal/*/*.go internal/desktop/*.m \
    packaging/Info.plist scripts/{build-app,source}.sh scripts/icon.swift scripts/measure-memory.py \
    web/README.md ui/{index.html,package.json,package-lock.json,tsconfig.json,vite.config.ts} \
    ui/src/*.ts ui/src/*.vue ui/src/components/*.vue ui/src/*.css ui/src/styles/*.css \
    docs/*.md docs/terminal.png docs/evidence/memory.csv docs/evidence/{apple,inspect-artifact,inspect-plist}.json; do
    [[ -f "$file" && ! -L "$file" ]] || { echo "文件缺失或为符号链接 $file" >&2; exit 1; }
    mkdir -p "$root/$(dirname "$file")"
    cp -p "$file" "$root/$file"
done
archive="BQShell-source.zip"
(cd "$work" && /usr/bin/zip -q -r -X "$archive" BQShell)
unzip -tq "$work/$archive"
mv "$work/$archive" dist/
(cd dist && shasum -a 256 "$archive" > "$archive.sha256" && cat "$archive.sha256")
