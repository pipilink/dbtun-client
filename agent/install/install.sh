#!/bin/sh
# dbtun: установщик программ клиента — коллектор и dbtun-prep — на сервер базы (docs/guide/01-setup.md).
#
# Ставит от пользователя базы (oracle) в ~/dbtun, root не нужен; от root — с --prefix (общая установка или база в
# контейнере на этом хосте: тогда программы запускают от root или пользователя с доступом к docker). Файлы берёт с сервиса dbtun (/dl/<версия>/) или из
# каталога рядом (архив для установки без сети), сверяет каждый с SHA256SUMS, а SHA256SUMS — с подписью ключом
# региона (нужен OpenSSL 3; без него — только хеши и https). Ключ клиента, карту имён и ключ загрузки (~/.dbtun) не
# трогает, cron не правит. В профиль оболочки дописывает одну строку с PATH (пометка «# dbtun», без повторов) —
# чтобы новые оболочки находили программы; --no-profile — не дописывать. Повторный запуск — обновление: прежняя
# версия остаётся в ~/dbtun/kit/ для отката.
# Дальше обновляет сам dbtun-prep (dbtun-prep update): подпись — всегда, ключом региона, встроенным в него.
#
# Значения @@…@@ подставляет сервис при выдаче (backend/dbtun/kit.py). Вывод — по-английски, как у dbtun-prep и
# коллектора: на сервере может не быть UTF-8. Только POSIX sh: dash, bash, ksh.
set -eu

SERVICE='@@SERVICE@@'
VERSION='@@VERSION@@'
REGION='@@REGION@@'
SIGNER='@@SIGNER@@'
SIGNER_PUB='@@SIGNER_PUB@@'
BUNDLE='@@BUNDLE@@'
FORMAT='dbtun-kit/1'

# шаблон из репозитория (не через сервис) — значений нет
case $SERVICE in @@*) SERVICE='' ;; esac
case $VERSION in @@*) VERSION='' ;; esac
case $REGION in @@*) REGION='' ;; esac
case $SIGNER in @@*) SIGNER='' ;; esac
case $SIGNER_PUB in @@*) SIGNER_PUB='' ;; esac
case $BUNDLE in @@*) BUNDLE='' ;; esac

usage() {
    cat <<EOF
dbtun-install: install the dbtun client programs (collector and dbtun-prep) on a database server

usage: sh dbtun-install.sh [options]

  --prefix DIR     where to install (default: ~/dbtun)
  --version V      kit version (default: ${VERSION:-the one the service offers})
  --from DIR       install from the files in DIR, without network (an unpacked offline kit)
  --service URL    dbtun service address (default: ${SERVICE:-none})
  --allow-http     allow a plain http service (development stand only)
  --no-profile     do not add DIR/bin to PATH in the shell profile (~/.bashrc and the login profile)
  --quiet          no progress lines, only the result at the end
  -h, --help       this help

Run it as the database OS user (oracle); root is not needed. As root give --prefix (e.g. /opt/dbtun):
a shared install, or a database in a Docker or Podman container on this host. DIR is changed, and one line
marked "# dbtun" is added to the shell profile of the user who runs it, so that new shells find the
programs (not with --no-profile).
The client key, the name map and the upload key in ~/.dbtun are not touched, cron is not edited.
Later versions: dbtun-prep update (the same layout; the signature is always checked).
Exit codes: 0 installed, 1 verification failed (nothing installed), 2 error, 3 service unreachable.
EOF
}

# Ход установки — строками в stderr по мере шагов (--quiet — нет): на медленной сети иначе не понять, идёт ли
# установка. say_start пишет начало строки («downloading X ... »), say_end — её конец; ошибка посреди строки — с новой.
QUIET=0
PARTIAL=0
say() { [ "$QUIET" = 1 ] || printf 'dbtun-install: %s\n' "$*" >&2; }
say_start() { [ "$QUIET" = 1 ] || { printf 'dbtun-install: %s ... ' "$*" >&2; PARTIAL=1; }; }
say_end() { [ "$QUIET" = 1 ] || { printf '%s\n' "$*" >&2; PARTIAL=0; }; }

fail() {
    code=$1
    shift
    [ "$PARTIAL" = 0 ] || printf 'failed\n' >&2
    PARTIAL=0
    printf 'dbtun-install: %s\n' "$*" >&2
    exit "$code"
}

PREFIX=''
FROM=''
ALLOW_HTTP=0
PROFILE=1
while [ $# -gt 0 ]; do
    case $1 in
        --prefix | --version | --from | --service)
            [ $# -ge 2 ] || fail 2 "$1 needs a value"
            case $1 in
                --prefix) PREFIX=$2 ;;
                --version) VERSION=$2 ;;
                --from) FROM=$2 ;;
                --service) SERVICE=$2 ;;
            esac
            shift 2
            ;;
        --allow-http) ALLOW_HTTP=1; shift ;;
        --no-profile) PROFILE=0; shift ;;
        --quiet) QUIET=1; shift ;;
        -h | --help) usage; exit 0 ;;
        *) usage >&2; fail 2 "unknown option: $1" ;;
    esac
done

# --- куда ------------------------------------------------------------------------------------------------------------
ROOT_USER=0
[ "$(id -u)" != 0 ] || ROOT_USER=1
if [ -z "$PREFIX" ]; then
    [ $ROOT_USER = 0 ] || fail 2 "running as root: run it as the database OS user (oracle), or give --prefix /opt/dbtun for a shared install"
    [ -n "${HOME:-}" ] || fail 2 "HOME is not set: give --prefix DIR"
    PREFIX=$HOME/dbtun
fi
case $PREFIX in /*) ;; *) PREFIX=$(pwd)/$PREFIX ;; esac
case $PREFIX in *"'"*) fail 2 "--prefix: no quotes in the path, please" ;; esac

# --- платформа ---------------------------------------------------------------------------------------------------
if [ -n "${DBTUN_KIT_PLATFORM:-}" ]; then
    PLATFORM=$DBTUN_KIT_PLATFORM
else
    os=$(uname -s)
    m=$(uname -m)
    [ "$os" = Linux ] || fail 2 "$os is not supported yet: the kit is for Linux (x86_64, aarch64, ppc64le)"
    case $m in
        x86_64 | amd64) PLATFORM=linux-x86_64 ;;
        aarch64 | arm64) PLATFORM=linux-aarch64 ;;
        ppc64le) PLATFORM=linux-ppc64le ;;
        i?86 | x86) fail 2 "32-bit Linux ($m) is not supported: the kit is for 64-bit x86_64, aarch64 and ppc64le" ;;
        *) fail 2 "architecture $m is not supported yet: the kit is for x86_64, aarch64 and ppc64le" ;;
    esac
fi

# --- ядро: dbtun-prep (Go) на Linux старше 2.6.32 не работает — падает при первом открытии файла (проверено на 2.6.22);
# Go 1.24 официально требует 3.2, между ними решает самопроверка ниже. DBTUN_KIT_KERNEL — для тестов.
kernel_check() {
    _rel=$1
    _v=$(printf '%s\n' "$_rel" | sed 's/[^0-9.].*$//')
    [ -n "$_v" ] || return 0
    _ifs=$IFS
    IFS=.
    # shellcheck disable=SC2086
    set -- $_v
    IFS=$_ifs
    case "${1:-}${2:-}${3:-0}" in *[!0-9]*) return 0 ;; esac
    { [ -n "${1:-}" ] && [ -n "${2:-}" ]; } || return 0
    _n=$(($1 * 1000000 + $2 * 1000 + ${3:-0}))
    if [ "$_n" -lt 2006032 ]; then
        fail 2 "Linux kernel $_rel is too old: dbtun-prep needs 2.6.32 or newer (RHEL and OL 6, SLES 11 SP1 and later); this server is not supported"
    fi
    if [ "$_n" -lt 3002000 ]; then
        KERNEL_NOTE="Linux kernel $_rel is older than 3.2 (the Go minimum): dbtun-prep passed its self-test here"
    fi
}
KERNEL_NOTE=''
if [ -n "${DBTUN_KIT_KERNEL:-}" ]; then
    kernel_check "$DBTUN_KIT_KERNEL"
elif [ -z "${DBTUN_KIT_PLATFORM:-}" ]; then
    kernel_check "$(uname -r)"
fi

# --- откуда ------------------------------------------------------------------------------------------------------
FETCH=''
if [ -z "$FROM" ] && [ "$BUNDLE" = 1 ]; then
    FROM=$(cd "$(dirname "$0")" && pwd)
fi
if [ -n "$FROM" ]; then
    [ -f "$FROM/SHA256SUMS" ] || fail 2 "$FROM has no SHA256SUMS: not an unpacked dbtun kit"
    SOURCE="files in $FROM"
else
    [ -n "$SERVICE" ] || fail 2 "no service address: give --service URL, or --from DIR with an offline kit"
    SERVICE=${SERVICE%/}
    case $SERVICE in
        https://*) ;;
        http://*) [ $ALLOW_HTTP = 1 ] || fail 2 "$SERVICE is plain http: the kit is fetched over https only (--allow-http is for a development stand)" ;;
        *) fail 2 "--service needs an https:// address, got: $SERVICE" ;;
    esac
    [ -n "$VERSION" ] || fail 2 "no kit version: give --version V"
    SOURCE=$SERVICE
    FETCH=${DBTUN_KIT_FETCH:-}
    if [ -z "$FETCH" ]; then
        if command -v curl >/dev/null 2>&1; then
            FETCH=curl
        elif command -v wget >/dev/null 2>&1; then
            FETCH=wget
            # BusyBox wget (Alpine, образы контейнеров) не знает --max-redirect и --tries: перенаправления он не
            # запрещает — подлинность держат хеши SHA256SUMS и подпись (OpenSSL 3)
            wget --help 2>&1 | grep -q -e '--max-redirect' || FETCH=busybox-wget
        else
            fail 2 "neither curl nor wget is installed: download the offline kit from the Programs page of the service"
        fi
    fi
fi

umask 022
if [ ! -d "$PREFIX" ]; then
    mkdir -p "$PREFIX" || fail 2 "cannot create $PREFIX"
    # в ~/dbtun ещё лягут каталоги запусков и карточки с настоящими именами
    [ "$PREFIX" != "${HOME:-}/dbtun" ] || chmod 700 "$PREFIX"
fi
TMP=$(mktemp -d "$PREFIX/.install.XXXXXX") || fail 2 "cannot write to $PREFIX"
trap 'rm -rf "$TMP"' EXIT
trap 'exit 130' INT TERM
mkdir "$TMP/files" "$TMP/kit"

say "installing kit${VERSION:+ $VERSION} from $SOURCE into $PREFIX"
if [ -n "${DBTUN_KIT_PLATFORM:-}" ]; then
    say "[1/5] this server: $PLATFORM (set by DBTUN_KIT_PLATFORM) ... ok"
else
    say "[1/5] this server: Linux $(uname -r), $PLATFORM${FETCH:+, $FETCH} ... ok"
fi

# get ИМЯ [optional] — файл комплекта в $TMP/files; сервис недоступен — код 3, ответил ошибкой — 2
get() {
    out="$TMP/files/$1"
    if [ -n "$FROM" ]; then
        if [ -f "$FROM/$1" ]; then
            cp "$FROM/$1" "$out"
            return 0
        fi
        [ "${2:-}" != optional ] || return 1
        fail 2 "$FROM/$1: not found"
    fi
    url="$SERVICE/dl/$VERSION/$1"
    rc=0
    case $FETCH in
        curl)
            proto='=https'
            [ $ALLOW_HTTP = 0 ] || proto='=https,http'
            curl -fsS --proto "$proto" --connect-timeout 20 --retry 2 --retry-delay 5 -o "$out" "$url" \
                2>"$TMP/err" || rc=$?
            ;;
        wget) wget -q --tries=3 --timeout=20 --max-redirect=0 -O "$out" "$url" 2>"$TMP/err" || rc=$? ;;
        busybox-wget)
            wget -q -T 20 -O "$out" "$url" 2>"$TMP/err" || rc=$?
            # код 1 у BusyBox — и сеть, и ответ сервиса с ошибкой: различаем по тексту
            [ $rc != 1 ] || ! grep -q 'server returned error' "$TMP/err" || rc=8
            ;;
        *) fail 2 "DBTUN_KIT_FETCH=$FETCH: curl or wget" ;;
    esac
    [ $rc != 0 ] || return 0
    rm -f "$out"
    [ "${2:-}" != optional ] || return 1
    err=$(tr '\n' ' ' <"$TMP/err")
    case $FETCH:$rc in
        curl:22 | wget:8 | busybox-wget:8) fail 2 "$url: the service answered with an error (is there kit $VERSION?) $err" ;;
    esac
    fail 3 "$url: service unreachable ($FETCH exit code $rc) $err"
}

sha() {
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$1" | cut -d' ' -f1
    elif command -v shasum >/dev/null 2>&1; then
        shasum -a 256 "$1" | cut -d' ' -f1
    elif command -v openssl >/dev/null 2>&1; then
        openssl dgst -sha256 "$1" | sed 's/^.*= *//'
    else
        fail 2 "no sha256sum, shasum or openssl: cannot check the files"
    fi
}

sum_of() {
    awk -v f="$1" '$2 == f { print $1; exit }' "$TMP/files/SHA256SUMS"
}

# check ИМЯ — файл сходится с SHA256SUMS; нет — 1 и MISMATCH с подробностями (решает вызывающий: скачать ещё раз)
MISMATCH=''
check() {
    want=$(sum_of "$1")
    have=$(sha "$TMP/files/$1")
    [ -n "$want" ] && [ "$want" = "$have" ] && return 0
    MISMATCH="$1: sha256 $have does not match SHA256SUMS (${want:-no line})"
    return 1
}

# размер файла: 812 KB, 8.1 MB
size_of() {
    wc -c <"$1" | awk '{ if ($1 >= 1048576) printf "%.1f MB", $1 / 1048576; else printf "%d KB", ($1 + 1023) / 1024 }'
}
now_s() { # секунды для «8.1 MB, 3 s»; date без +%s — 0, время не пишется
    _s=$(date +%s 2>/dev/null) || _s=0
    case $_s in '' | *[!0-9]*) _s=0 ;; esac
    echo "$_s"
}

# Проверка подписи SHA256SUMS ключом региона: Ed25519 над «dbtun-kit/1\n» + SHA256SUMS. OpenSSL 3 умеет её
# (pkeyutl -rawin); сначала — самопроверка на известной подписи: openssl без Ed25519 (FIPS) не повод отказать.
SELFTEST_PUB='MCowBQYDK2VwAyEAA6EHv/POEL4dcN0Y50vAmWfk1jCbpQ1fHdyGZBJVMbg='
SELFTEST_SIG='i77oB8jGb8aLXRX/zSVc9hjy8PgfsQQE7vDnHk42f7qlvgSSqopimMOP77QSq+FwJHENCKRkDt6Il3G88KDtAA=='
verify_ed25519() { # публичный ключ (base64 SPKI), сообщение, подпись
    printf '%s\n' '-----BEGIN PUBLIC KEY-----' "$1" '-----END PUBLIC KEY-----' >"$TMP/pub.pem"
    openssl pkeyutl -verify -pubin -inkey "$TMP/pub.pem" -rawin -in "$2" -sigfile "$3" >/dev/null 2>&1
}
signature() {
    [ -n "$SIGNER_PUB" ] || { SIGSTATE='not checked: no region key (the installer did not come from the service)'; return 0; }
    [ -f "$TMP/files/SHA256SUMS.sig" ] || { SIGSTATE='not checked: the kit is not signed'; return 0; }
    command -v openssl >/dev/null 2>&1 || { SIGSTATE='not checked: no openssl (files checked by sha256 over https)'; return 0; }
    v=$(openssl version 2>/dev/null || true)
    case $v in
        "OpenSSL 3"* | "OpenSSL 4"*) ;;
        *) SIGSTATE="not checked: needs OpenSSL 3, here ${v:-unknown}"; return 0 ;;
    esac
    printf '%s\n' "$FORMAT self-test" >"$TMP/selftest.msg"
    printf '%s' "$SELFTEST_SIG" | openssl base64 -d -A >"$TMP/selftest.sig" 2>/dev/null || true
    if ! verify_ed25519 "$SELFTEST_PUB" "$TMP/selftest.msg" "$TMP/selftest.sig"; then
        SIGSTATE='not checked: this openssl cannot verify Ed25519 (FIPS mode?)'
        return 0
    fi
    { printf '%s\n' "$FORMAT"; cat "$TMP/files/SHA256SUMS"; } >"$TMP/sums.msg"
    verify_ed25519 "$SIGNER_PUB" "$TMP/sums.msg" "$TMP/files/SHA256SUMS.sig" ||
        fail 1 "SHA256SUMS signature does not match region key $SIGNER: the kit is damaged or replaced, nothing installed"
    SIGSTATE="valid (region key $SIGNER)"
}

# --- скачать и сверить ---------------------------------------------------------------------------------------
# fetch_all — SHA256SUMS, подпись и файлы платформы в $TMP/files, с ходом по строке на файл
fetch_one() {
    t0=$(now_s)
    if [ -n "$FROM" ]; then say_start "[2/5] reading $1"; else say_start "[2/5] downloading $1"; fi
    get "$@" || { say_end "none"; return 1; }
    t=$(($(now_s) - t0))
    if [ "$t" -ge 2 ]; then say_end "ok ($(size_of "$TMP/files/$1"), $t s)"; else say_end "ok ($(size_of "$TMP/files/$1"))"; fi
}
fetch_all() {
    rm -f "$TMP/files/"*
    fetch_one SHA256SUMS
    [ -z "$SIGNER_PUB" ] || fetch_one SHA256SUMS.sig optional || true
    PREP=dbtun-prep-$PLATFORM
    [ -n "$(sum_of "$PREP")" ] || fail 2 "the kit has no dbtun-prep for $PLATFORM"
    COLL=$(awk '$2 ~ /^dbtun-collector-oracle-[0-9.]+\.tar\.gz$/ { print $2; exit }' "$TMP/files/SHA256SUMS")
    [ -n "$COLL" ] || fail 2 "the kit has no collector"
    # коллектор PostgreSQL — с комплекта 0.1.30
    COLLPG=$(awk '$2 ~ /^dbtun-collector-postgres-[0-9.]+\.tar\.gz$/ { print $2; exit }' "$TMP/files/SHA256SUMS")
    for f in KIT "$PREP" "$COLL" $COLLPG; do
        fetch_one "$f"
    done
}
# verify_all — подпись SHA256SUMS (не сходится — отказ сразу) и хеш каждого файла (не сходится — 1)
verify_all() {
    say_start "[3/5] checking hashes and signature"
    SIGSTATE=''
    signature
    for f in KIT "$PREP" "$COLL" $COLLPG; do
        check "$f" || { say_end "mismatch"; return 1; }
    done
    say_end "ok"
}
fetch_all
if ! verify_all; then
    [ -z "$FROM" ] || fail 1 "$MISMATCH: the file is damaged or replaced, nothing installed"
    # SHA256SUMS и файл — с разных выкладок сервиса (обновился, пока шло скачивание): ещё раз, всё заново
    say "$MISMATCH: the service may have been updated during installation, downloading again"
    fetch_all
    verify_all || fail 1 "$MISMATCH: the file is damaged or replaced, nothing installed (if the service was updated again meanwhile, run the installer once more)"
fi
[ "$(awk '$1 == "format" { print $2; exit }' "$TMP/files/KIT")" = "$FORMAT" ] || fail 2 "KIT: not $FORMAT"
KV=$(awk '$1 == "version" { print $2; exit }' "$TMP/files/KIT")
CV=$(awk '$1 == "collector" { print $3; exit }' "$TMP/files/KIT")
[ -z "$VERSION" ] || [ "$VERSION" = "$KV" ] || fail 1 "asked for kit $VERSION, the files are kit $KV"
VERSION=$KV
case $VERSION in *[!0-9.]* | '') fail 2 "KIT: bad version '$VERSION'" ;; esac

# --- собрать каталог версии ------------------------------------------------------------------------------------
cp "$TMP/files/$PREP" "$TMP/kit/dbtun-prep"
chmod 755 "$TMP/kit/dbtun-prep"
mkdir "$TMP/x"
(cd "$TMP/x" && gzip -dc "$TMP/files/$COLL" | tar xf -)
[ -f "$TMP/x/dbtun-collector-oracle-$CV/collect.sh" ] || fail 2 "$COLL: no dbtun-collector-oracle-$CV/collect.sh inside"
mv "$TMP/x/dbtun-collector-oracle-$CV" "$TMP/kit/collector"
if [ -n "$COLLPG" ]; then
    (cd "$TMP/x" && gzip -dc "$TMP/files/$COLLPG" | tar xf -)
    [ -f "$TMP/x/dbtun-collector-postgres-$CV/collect.sh" ] ||
        fail 2 "$COLLPG: no dbtun-collector-postgres-$CV/collect.sh inside"
    mv "$TMP/x/dbtun-collector-postgres-$CV" "$TMP/kit/collector-pg"
fi
cp "$TMP/files/KIT" "$TMP/files/SHA256SUMS" "$TMP/kit/"
[ ! -f "$TMP/files/SHA256SUMS.sig" ] || cp "$TMP/files/SHA256SUMS.sig" "$TMP/kit/"
# откуда поставлено — для dbtun-prep update (адрес сервиса без ключей и паролей)
[ -n "$FROM" ] || printf '%s\n' "$SERVICE" >"$TMP/kit/SERVICE"
say_start "[4/5] dbtun-prep self-test"
if ! out=$("$TMP/kit/dbtun-prep" version 2>&1); then
    fail 2 "dbtun-prep does not run here ($out): is $PREFIX on a noexec file system? Give --prefix on another one"
fi
# самопроверка: файлы, запуск программ, сеть — на ядре, которое рантайм Go не поддерживает, он падает здесь, до установки
if "$TMP/kit/dbtun-prep" help 2>/dev/null | grep "dbtun-prep selftest" >/dev/null; then
    if ! st=$("$TMP/kit/dbtun-prep" selftest --dir "$TMP" 2>&1); then
        fail 2 "dbtun-prep does not work on this server: $(printf '%s\n' "$st" | head -n 1)"
    fi
fi
case $out in
    *"oracle-$CV"*) ;;
    *) fail 1 "dbtun-prep $VERSION does not know collector $CV: the kit is inconsistent" ;;
esac
if [ -n "$COLLPG" ]; then
    case $out in
        *"postgres-$CV"*) ;;
        *) fail 1 "dbtun-prep $VERSION does not know collector postgres $CV: the kit is inconsistent" ;;
    esac
fi
say_end "ok"

# --- поставить: kit/<версия>, current, bin -----------------------------------------------------------------------
say_start "[5/5] installing into $PREFIX/kit/$VERSION"
mkdir -p "$PREFIX/kit" "$PREFIX/bin"
if [ -e "$PREFIX/current" ] && [ ! -L "$PREFIX/current" ]; then
    fail 2 "$PREFIX/current is not a link: move it away first"
fi
[ ! -e "$PREFIX/kit/$VERSION" ] || mv "$PREFIX/kit/$VERSION" "$TMP/old"
mv "$TMP/kit" "$PREFIX/kit/$VERSION"
rm -f "$PREFIX/current"
ln -s "kit/$VERSION" "$PREFIX/current"
rm -f "$PREFIX/bin/dbtun-prep" "$PREFIX/bin/dbtun-collect" "$PREFIX/bin/dbtun-collect-pg"
ln -s ../current/dbtun-prep "$PREFIX/bin/dbtun-prep"
cat >"$PREFIX/bin/dbtun-collect" <<EOF
#!/bin/sh
# dbtun: collector of the installed kit ($PREFIX/current), written by dbtun-install
exec bash '$PREFIX/current/collector/collect.sh' "\$@"
EOF
chmod 755 "$PREFIX/bin/dbtun-collect"
cat >"$PREFIX/bin/dbtun-collect-pg" <<EOF
#!/bin/sh
# dbtun: PostgreSQL collector of the installed kit ($PREFIX/current), written by dbtun-install
[ -f '$PREFIX/current/collector-pg/collect.sh' ] || { echo 'dbtun-collect-pg: the installed kit has no PostgreSQL collector (kit 0.1.30 and later)' >&2; exit 2; }
exec bash '$PREFIX/current/collector-pg/collect.sh' "\$@"
EOF
chmod 755 "$PREFIX/bin/dbtun-collect-pg"
OLD=$(ls "$PREFIX/kit" | grep -v -x -F "$VERSION" | tr '\n' ' ' || true)
say_end "ok"
[ "$QUIET" = 1 ] || echo >&2

# --- PATH в профиле оболочки -------------------------------------------------------------------------------------
# Одна строка с пометкой «# dbtun»: ~/.bashrc (интерактивные оболочки, docker exec, su) и профиль входа, если он не
# подключает ~/.bashrc (первый из ~/.bash_profile, ~/.bash_login, ~/.profile; нет ни одного — ~/.profile: его читают
# bash, sh и ksh при входе). Строка сама не дублирует каталог в PATH, повторная установка её не повторяет; файл, где
# каталог уже есть (своя строка DBA), не трогаем. От root — так же, в профиль root: база в контейнере на этом хосте
# (Docker, Podman) — программы запускает root или пользователь с доступом к docker (с 0.1.47; раньше профиль root не
# менялся и dbtun-prep не находился).
PATH_LINE="case \":\$PATH:\" in *\":$PREFIX/bin:\"*) ;; *) export PATH=\"$PREFIX/bin:\$PATH\" ;; esac  # dbtun"
PROFILE_ADDED=''
PROFILE_HAD=''
PROFILE_FAILED=''
shown() { case $1 in "$HOME"/*) printf '~/%s' "${1#"$HOME"/}" ;; *) printf '%s' "$1" ;; esac; }
has_path() {
    [ -f "$1" ] || return 1
    grep -q -F -e "$PREFIX/bin" "$1" && return 0
    [ "$PREFIX" = "$HOME/dbtun" ] && grep -q -F -e '$HOME/dbtun/bin' -e '${HOME}/dbtun/bin' -e '~/dbtun/bin' "$1"
}
add_path() {
    if has_path "$1"; then
        PROFILE_HAD="$PROFILE_HAD $(shown "$1")"
        return 0
    fi
    if { [ ! -s "$1" ] || [ -z "$(tail -c 1 "$1")" ] || echo; printf '%s\n' "$PATH_LINE"; } 2>/dev/null >>"$1"; then
        PROFILE_ADDED="$PROFILE_ADDED $(shown "$1")"
    else
        PROFILE_FAILED="$PROFILE_FAILED $(shown "$1")"
    fi
}
PROFILE_WHY=''
if [ $PROFILE = 0 ]; then
    PROFILE_WHY='--no-profile'
elif [ -z "${HOME:-}" ]; then
    PROFILE_WHY='no HOME'
else
    case $PREFIX in *[\"\$\`\\]*) PROFILE_WHY='quotes or $ in the path' ;; esac
fi
if [ -z "$PROFILE_WHY" ]; then
    add_path "$HOME/.bashrc"
    LOGIN=''
    for f in "$HOME/.bash_profile" "$HOME/.bash_login" "$HOME/.profile"; do
        if [ -f "$f" ]; then LOGIN=$f; break; fi
    done
    if [ -z "$LOGIN" ]; then
        add_path "$HOME/.profile"
    elif ! grep -q 'bashrc' "$LOGIN"; then
        add_path "$LOGIN"
    fi
fi

# --- итог и что дальше ---------------------------------------------------------------------------------------
# docker или podman на хосте: база может быть в контейнере — сбор через --docker NAME, psql и sqlplus здесь не нужны;
# от root — программы запускают здесь (на хосте пользователя базы обычно нет)
CTR=''
if command -v docker >/dev/null 2>&1; then
    CTR=docker
elif command -v podman >/dev/null 2>&1; then
    CTR=podman
fi
echo "dbtun kit $VERSION installed in $PREFIX (from $SOURCE)"
echo "  dbtun-prep $VERSION, $PLATFORM: $PREFIX/bin/dbtun-prep"
echo "  collector oracle $CV: $PREFIX/bin/dbtun-collect"
[ -z "$COLLPG" ] || echo "  collector postgres $CV: $PREFIX/bin/dbtun-collect-pg"
echo "  files match SHA256SUMS; signature: $SIGSTATE"
[ -z "$KERNEL_NOTE" ] || echo "  $KERNEL_NOTE"
[ -z "$OLD" ] || echo "  previous versions kept: $OLD(roll back: ln -sfn kit/<version> $PREFIX/current)"
command -v bash >/dev/null 2>&1 || echo "  warning: no bash here, the collector needs it"
HAS_SQLPLUS=0
HAS_PSQL=0
command -v sqlplus >/dev/null 2>&1 && HAS_SQLPLUS=1
command -v psql >/dev/null 2>&1 && HAS_PSQL=1
if [ $HAS_SQLPLUS = 0 ] && [ $HAS_PSQL = 0 ] && [ -n "$CTR" ]; then
    echo "  note: neither sqlplus nor psql here: fine for a database in a $CTR container (the collectors run them inside it, --$CTR NAME)"
elif [ $HAS_SQLPLUS = 0 ] && [ $HAS_PSQL = 0 ]; then
    echo "  note: neither sqlplus nor psql is in PATH: the Oracle collector needs sqlplus (set ORACLE_HOME and PATH first), the PostgreSQL one — psql"
fi
echo
EXPORT="export PATH=\"$PREFIX/bin:\$PATH\""
[ -z "$PROFILE_ADDED" ] || echo "PATH: added $PREFIX/bin in$PROFILE_ADDED (new shells find dbtun-prep and the collectors)"
[ -z "$PROFILE_HAD" ] || echo "PATH: already set in$PROFILE_HAD"
[ -z "$PROFILE_FAILED" ] || echo "PATH: cannot write$PROFILE_FAILED: add the line yourself:  $EXPORT"
if [ -n "$PROFILE_WHY" ]; then
    echo "Add to PATH (e.g. in ~/.bash_profile):  $EXPORT"
else
    case ":$PATH:" in
        *":$PREFIX/bin:"*) ;;
        *) echo "This shell: $EXPORT   (or open a new one)" ;;
    esac
fi
if [ $ROOT_USER = 1 ]; then
    if [ -z "$CTR" ]; then
        echo "Next: run the programs as the database OS user (oracle, postgres), not root:"
        echo "  let it read $PREFIX and add $PREFIX/bin to its PATH (e.g. in its ~/.bash_profile):  $EXPORT"
        exit 0
    fi
    echo "Database in a $CTR container on this host: run the programs here as root (or a user allowed to run $CTR)."
    echo "Database running on this server itself, not in a container: run them as its OS user (oracle, postgres)."
fi
http=''
case $SERVICE in http://*) http=' --allow-http' ;; esac
echo "Next:"
if [ -f "$HOME/.dbtun/client.key" ]; then
    echo "  client key: $HOME/.dbtun/client.key is there, kept as is"
else
    echo "  client key: dbtun-prep init --region ${REGION:-ru|global}   (on a second server: dbtun-prep restore --region ${REGION:-ru|global})"
fi
if [ -f "$HOME/.dbtun/upload.token" ]; then
    echo "  upload key: dbtun-prep send --check$http"
else
    echo "  upload key (if this server reaches the service): your organization admin issues it on the Organization page"
fi
if [ -n "$CTR" ] && [ $HAS_PSQL = 0 ] && [ $HAS_SQLPLUS = 0 ]; then
    echo "  collect (database in a $CTR container): dbtun-collect-pg --$CTR NAME --out ~/dbtun/runs   (Oracle: dbtun-collect --$CTR NAME --out ~/dbtun/runs)"
elif [ $HAS_PSQL = 1 ] && [ $HAS_SQLPLUS = 0 ] && [ -n "$COLLPG" ]; then
    echo "  collect: dbtun-collect-pg --list, then dbtun-collect-pg --out ~/dbtun/runs"
else
    echo "  collect: dbtun-collect --list, then dbtun-collect --out ~/dbtun/runs"
    [ -z "$COLLPG" ] || echo "  PostgreSQL: dbtun-collect-pg --list, then dbtun-collect-pg --out ~/dbtun/runs"
fi
echo "  update later: dbtun-prep update$http   (checks the kit signature with the region key built into dbtun-prep)"
[ -z "$SERVICE" ] || echo "  guide: $SERVICE/#/docs/01-setup"
