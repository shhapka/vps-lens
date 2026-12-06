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
    version=v0.2.2
    machine=$(uname -m)
    case "$machine" in
        x86_64|amd64)
            asset=vps-lens-linux-amd64
            checksum=c4dd96931097a334904ed81f4c8a6eb7e1191de21a243b05b4f8bfdd066183eb
            ;;
        aarch64|arm64)
            asset=vps-lens-linux-arm64
            checksum=4e8ee24a3cca62b1c5a7b15e37ffa492fd32ed1eaf399c9e604697b8fc130f2d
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
