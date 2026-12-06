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
    version=v0.4.1
    machine=$(uname -m)
    case "$machine" in
        x86_64|amd64)
            asset=vps-lens-linux-amd64
            checksum=187bbeb719380065d114653500bf5c23ec778d0421feb4f050af48b7b3881bff
            ;;
        aarch64|arm64)
            asset=vps-lens-linux-arm64
            checksum=9b27b07d3cef20b63965aada0b3830926c14b542b8634f123be066cb79305f78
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
