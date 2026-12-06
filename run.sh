#!/bin/sh
set -eu

fail() {
    printf 'VPS Lens: %s\n' "$1" >&2
    exit 1
}

main() {
    system=$(uname -s)
    [ "$system" = Linux ] || fail "поддерживается Linux (обнаружено $system)"

    # Update the version and both checksums together when publishing a new build.
    version=v0.2.1
    machine=$(uname -m)
    case "$machine" in
        x86_64|amd64)
            asset=vps-lens-linux-amd64
            checksum=028f74c33dbc4442c22c755bc92b9ddf93e1a526ce0380e12313b61f4a49f22a
            ;;
        aarch64|arm64)
            asset=vps-lens-linux-arm64
            checksum=64223df3bd6ca06b37ac536c7220ade282cd80fa5eaa78c923c7c06ada6070fb
            ;;
        *) fail "архитектура $machine не поддерживается (доступны x86-64 и ARM64)" ;;
    esac

    for tool in curl sha256sum mktemp; do
        command -v "$tool" >/dev/null 2>&1 || fail "для запуска нужен $tool"
    done

    directory=$(mktemp -d -- "${TMPDIR:-/tmp}/vps-lens.XXXXXXXX") || fail 'не удалось создать временный каталог'
    binary=$directory/vps-lens
    trap 'rm -f -- "$binary"; rmdir -- "$directory"' EXIT
    trap 'exit 129' HUP
    trap 'exit 130' INT
    trap 'exit 143' TERM

    url=https://github.com/shhapka/vps-lens/releases/download/$version/$asset
    curl -q -fsSL --proto '=https' --proto-redir '=https' \
        --connect-timeout 10 --max-time 90 --output "$binary" "$url" || fail "не удалось скачать $asset"

    if ! (cd "$directory" && printf '%s  vps-lens\n' "$checksum" | sha256sum -c - >/dev/null); then
        fail "контрольная сумма $asset не совпала"
    fi

    chmod 700 "$binary"
    "$binary" "$@"
}

main "$@"
