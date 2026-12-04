#!/bin/sh
# Воспроизводимая сборка: собрать dbtun-prep и архивы коллектора этого тега и сверить их с выпуском сервиса dbtun.
#
#   ./verify.sh [адрес сервиса]          по умолчанию — адрес из README
#
# Нужны: Go 1.21+ (нужную версию из GO_VERSION он скачает сам), python3 с PyYAML, curl, sha256sum или shasum.
# OpenSSL 3 — по желанию: проверка подписи SHA256SUMS открытым ключом региона из agent/internal/region/keys/prod.
# Код выхода: 0 — все файлы совпали, 1 — что-то не совпало, 2 — не удалось собрать или скачать.
set -eu

SERVICE=${1:-https://dbtun.ru}
SERVICE=${SERVICE%/}
HERE=$(cd "$(dirname "$0")" && pwd)
KIT=$(sed -n 's/^kit=//p' "$HERE/KIT_VERSION")
COLLECTOR=$(sed -n 's/^collector=//p' "$HERE/KIT_VERSION")
GOV=$(cat "$HERE/GO_VERSION")
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT INT TERM

sha() { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi; }
die() { echo "verify: $*" >&2; exit 2; }

echo "verify: kit $KIT (collector $COLLECTOR), Go $GOV, service $SERVICE"
curl -fsSL "$SERVICE/dl/$KIT/SHA256SUMS" -o "$WORK/SHA256SUMS" || die "на сервисе нет выпуска $KIT ($SERVICE/dl/$KIT/SHA256SUMS)"

# подпись SHA256SUMS: Ed25519 ключом региона над «dbtun-kit/1\n» + SHA256SUMS (как у установщика и dbtun-prep update)
SIG="not checked"
if curl -fsSL "$SERVICE/dl/$KIT/SHA256SUMS.sig" -o "$WORK/SHA256SUMS.sig" 2>/dev/null; then
    case $(openssl version 2>/dev/null || true) in
    "OpenSSL 3"* | "OpenSSL 4"*)
        { printf 'dbtun-kit/1\n'; cat "$WORK/SHA256SUMS"; } >"$WORK/sums.msg"
        SIG="not valid for any region key in agent/internal/region/keys/prod"
        for f in "$HERE"/agent/internal/region/keys/prod/*.json; do
            raw=$(tr -d ' \n' <"$f" | sed -n 's/.*"signer":{[^}]*"public":"\([^"]*\)".*/\1/p')
            [ -n "$raw" ] || continue
            # открытый ключ Ed25519 (32 байта) → SubjectPublicKeyInfo в PEM
            { printf '\060\052\060\005\006\003\053\145\160\003\041\000'; printf '%s' "$raw" | openssl base64 -d -A; } |
                openssl base64 -A >"$WORK/spki.b64"
            printf '%s\n' '-----BEGIN PUBLIC KEY-----' "$(cat "$WORK/spki.b64")" '-----END PUBLIC KEY-----' >"$WORK/pub.pem"
            if openssl pkeyutl -verify -pubin -inkey "$WORK/pub.pem" -rawin -in "$WORK/sums.msg" \
                -sigfile "$WORK/SHA256SUMS.sig" >/dev/null 2>&1; then
                SIG="valid (region key $(basename "$f" .json))"
                break
            fi
        done
        ;;
    *) SIG="not checked: needs OpenSSL 3" ;;
    esac
fi
echo "verify: SHA256SUMS signature: $SIG"

mkdir -p "$WORK/out"
for t in amd64:x86_64 arm64:aarch64 ppc64le:ppc64le; do
    (cd "$HERE/agent" && GOTOOLCHAIN="go$GOV" CGO_ENABLED=0 GOOS=linux GOARCH=${t%%:*} \
        go build -trimpath -buildvcs=false -o "$WORK/out/dbtun-prep-linux-${t##*:}" ./cmd/dbtun-prep) ||
        die "go build linux/${t%%:*} не удался"
done
for d in oracle postgres; do
    python3 "$HERE/collector/build/build.py" --dbms "$d" --out "$WORK/coll" >/dev/null || die "сборка коллектора $d не удалась"
    cp "$WORK/coll/dbtun-collector-$d-$COLLECTOR.tar.gz" "$WORK/out/"
done

bad=0
for f in "$WORK"/out/*; do
    n=$(basename "$f")
    want=$(awk -v n="$n" '$2 == n { print $1 }' "$WORK/SHA256SUMS")
    got=$(sha "$f")
    if [ -z "$want" ]; then
        echo "MISSING $n: нет в SHA256SUMS выпуска"; bad=1
    elif [ "$want" = "$got" ]; then
        echo "OK      $n  $got"
    else
        echo "DIFF    $n  собрано $got, в выпуске $want"; bad=1
    fi
done
case $SIG in valid*) ;; "not checked"*) ;; *) bad=1 ;; esac
[ $bad -eq 0 ] && echo "verify: kit $KIT is built from this source" || echo "verify: MISMATCH"
exit $bad
