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
    version=v0.4.3
    machine=$(uname -m)
    case "$machine" in
        x86_64|amd64)
            asset=vps-lens-linux-amd64
            checksum=2e096e941b45f53fc23fa61cb0895be3da42e161e753eaba77ba8076ecdb3e8a
            ;;
        aarch64|arm64)
            asset=vps-lens-linux-arm64
            checksum=753ff0b92b848904c2e45b8d8e21abd1b89329af7f4bd7f8f595385f2eb5fdba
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
