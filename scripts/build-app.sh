#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ "$(uname -s)" != Darwin || ! -f web/dist/index.html ]]; then
    echo "请在 macOS 上运行 make app 或 make package" >&2
    exit 1
fi
export MACOSX_DEPLOYMENT_TARGET=13.0
export CGO_ENABLED=1
export CGO_CFLAGS="-O2 -g -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"
export CGO_LDFLAGS="-mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"
arch="$(go env GOARCH)"
mkdir -p build dist
work="$(mktemp -d "$PWD/build/stage.XXXXXX")"
trap 'rm -rf "$work"' EXIT
app="$work/BQShell.app"
bin="$app/Contents/MacOS"
res="$app/Contents/Resources"
mkdir -p "$bin" "$res" "$work/BQShell.iconset"
cp packaging/Info.plist "$app/Contents/"
plutil -lint "$app/Contents/Info.plist"
go build -mod=readonly -trimpath -ldflags="-s -w" -o "$bin/BQShell" .
swiftc -O -o "$work/icon" scripts/icon.swift
"$work/icon" "$work/BQShell.iconset"
iconutil --convert icns --output "$res/BQShell.icns" "$work/BQShell.iconset"
cp web/dist/licenses.md "$res/WebLicenses.md"
go list -deps -mod=readonly -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' . | LC_ALL=C sort -u > "$work/modules"
goroot="$(go env GOROOT)"
go_license="$goroot/LICENSE"
if [[ ! -f "$go_license" && "${goroot##*/}" == libexec ]]; then
    go_license="$goroot/../LICENSE"
fi
{
    printf '# Go\n\n'
    cat "$go_license"
    while read -r package version path; do
        [[ -n "$path" ]] || continue
        printf '\n\n# %s %s\n\n' "$package" "$version"
        cat "$path/LICENSE"
    done < "$work/modules"
} > "$res/GoLicenses.md"
# A stable signing identity keeps Keychain access valid across local rebuilds.
identity="${BQ_SIGN_IDENTITY:-}"
if [[ -z "$identity" && -e .git ]]; then
    identity="$(git config --local --get bqshell.signIdentity)" || [[ $? -eq 1 ]]
fi
codesign --force --sign "${identity:--}" --timestamp=none "$app"
codesign --verify --deep --strict --verbose=2 "$app"
if [[ -e dist/BQShell.app ]]; then mv dist/BQShell.app "$work/previous.app"; fi
mv "$app" dist/
echo "已生成 $PWD/dist/BQShell.app"
if [[ "${1:-}" = --package ]]; then
    archive="BQShell-macOS-$arch.zip"
    ditto -c -k --keepParent --norsrc dist/BQShell.app "$work/$archive"
    unzip -tq "$work/$archive"
    mv "$work/$archive" dist/
    (cd dist && shasum -a 256 "$archive" > "$archive.sha256" && cat "$archive.sha256")
fi
