#!/bin/bash
# Поддельный docker для тестов коллектора (--docker NAME): «контейнер» — эта же машина, пути в нём — пути здесь.
# Каждый вызов пишется в FAKE_DOCKER_LOG. FAKE_DOCKER_STATE — ответ inspect (true, false, missing),
# FAKE_DOCKER_NOBASH=1 — в контейнере нет bash, FAKE_PG_USER — POSTGRES_USER контейнера.
[ -n "${FAKE_DOCKER_LOG:-}" ] && printf '%s\n' "$*" >> "$FAKE_DOCKER_LOG"
cmd=$1
shift
case "$cmd" in
    inspect)
        [ "${FAKE_DOCKER_STATE:-true}" = missing ] && { echo "Error: No such object: ${*: -1}" >&2; exit 1; }
        echo "${FAKE_DOCKER_STATE:-true}" ;;
    exec)
        envs=()
        while [ $# -gt 0 ]; do
            case "$1" in
                -u) shift 2 ;;
                -w) cd "$2" || exit 126; shift 2 ;;
                -e) case "$2" in *=*) envs[${#envs[@]}]=$2 ;; *) eval "envs[\${#envs[@]}]=\"$2=\${$2}\"" ;; esac; shift 2 ;;
                -i|-t) shift ;;
                *) break ;;
            esac
        done
        shift                                                   # имя контейнера
        if [ "${FAKE_DOCKER_NOBASH:-0}" = 1 ] && [ "$1 $2 $3" = "sh -c command -v bash" ]; then exit 1; fi
        if [ "$1" = printenv ]; then
            [ "$2" = POSTGRES_USER ] && [ -n "${FAKE_PG_USER:-}" ] && echo "$FAKE_PG_USER"
            exit 0
        fi
        if [ ${#envs[@]} -gt 0 ]; then exec env "${envs[@]}" "$@"; else exec "$@"; fi ;;
    cp)
        src=${1#*:}
        dst=${2#*:}
        case "$src" in
            */.) mkdir -p "$dst" && cp -R "$src" "$dst/" ;;
            *)   cp -R "$src" "$dst" ;;
        esac ;;
    *)
        echo "fake docker: unknown command $cmd" >&2
        exit 2 ;;
esac
