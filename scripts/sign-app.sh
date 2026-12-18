#!/bin/bash
# Called with the staged app, before installing or archiving it.
set -euo pipefail
cd "$(dirname "$0")/.."
app="${1:?missing staged app}"
identity="${BQ_SIGN_IDENTITY:-}"
if [[ -z "$identity" && -e .git ]]; then
    identity="$(git config --local --get bqshell.signIdentity)" || [[ $? -eq 1 ]]
fi
codesign --force --sign "${identity:--}" --timestamp=none "$app"
if [[ "${identity:--}" == - ]]; then
    echo "临时签名在重新构建后可能触发钥匙串授权，请配置 BQ_SIGN_IDENTITY 或 bqshell.signIdentity。" >&2
elif ! codesign --verify -R='anchor apple generic' "$app" 2>/dev/null; then
    # Without an Apple team, Keychain also checks the caller's CDHash. Keep the
    # caller independent of application changes and pin both XPC peers to this leaf.
    prefix="$(dirname "$app")/signer-"
    codesign --display --extract-certificates="$prefix" "$app"
    fingerprint="$(shasum -a 1 "${prefix}0" | cut -d' ' -f1)"
    [[ "$fingerprint" =~ ^[0-9a-f]{40}$ ]]
    service="$app/Contents/XPCServices/BQShellVault.xpc"
    mkdir -p "$service/Contents/MacOS"
    cp packaging/Vault.plist "$service/Contents/Info.plist"
    xcrun clang -arch "$(lipo -archs "$app/Contents/MacOS/BQShell")" -mmacosx-version-min=13.0 \
        -Os -fobjc-arc -framework Foundation -framework Security \
        "-DBQ_VAULT_SIGNER=\"$fingerprint\"" internal/desktop/keychain_darwin.m \
        -o "$service/Contents/MacOS/BQShellVault"
    plutil -insert BQVaultSigner -string "$fingerprint" "$app/Contents/Info.plist"
    for target in "$service" "$app"; do
        codesign --force --sign "$fingerprint" --timestamp=none --options runtime "$target"
    done
fi
codesign --verify --deep --strict --verbose=2 "$app"
