# dbtun-collector: база в контейнере. bash 3.0+, только POSIX-утилиты.
# Подключается из collect.sh: . "$HERE/lib/container.sh"
#
# detect_runtime — в какой среде работает коллектор (target.runtime манифеста): docker, podman, kubernetes, container
#   (другая) или пусто — не в контейнере. Признаки — как у os.inv.host: /.dockerenv, /run/.containerenv, cgroup.
# container_mode DBMS ARGS... — сбор с хоста (--docker NAME, --podman NAME): коллектор копируется во временный каталог
#   контейнера базы, работает там от пользователя базы (oracle, postgres), каталог запуска забирается на хост, временный
#   каталог удаляется. В контейнере ничего не остаётся и не ставится; ключ клиента и dbtun-prep — на хосте.

detect_runtime() {
    case "${DBTUN_RUNTIME:-}" in docker|podman|kubernetes|container) echo "$DBTUN_RUNTIME"; return ;; esac
    if [ -f /run/.containerenv ]; then
        echo podman
    elif [ -f /.dockerenv ]; then
        echo docker
    elif [ -n "${KUBERNETES_SERVICE_HOST:-}" ]; then
        echo kubernetes
    elif grep -qE 'docker|kubepods|containerd|lxc|libpod' /proc/1/cgroup 2>/dev/null; then
        echo container
    fi
}

# container_wanted ARGS... — есть ли в аргументах --docker или --podman
container_wanted() {
    for _a in "$@"; do
        case "$_a" in --docker|--podman) return 0 ;; esac
    done
    return 1
}

container_mode() {
    _dbms=$1
    shift
    _engine=''
    _name=''
    _user=''
    _out=.
    _connect=0
    _job=''
    _args=()
    while [ $# -gt 0 ]; do
        case "$1" in
            --docker|--podman)
                [ $# -ge 2 ] || fatal "option $1 needs a container name"
                [ -z "$_name" ] || fatal "give only one of --docker, --podman"
                _engine=${1#--}; _name=$2; shift 2 ;;
            --exec-user)
                [ $# -ge 2 ] || fatal "option $1 needs a value"
                _user=$2; shift 2 ;;
            --out)
                [ $# -ge 2 ] || fatal "option $1 needs a value"
                _out=$2; shift 2 ;;
            --connect)
                _connect=1; _args[${#_args[@]}]=$1; shift ;;
            # задание сервиса — файл на хосте: копируется в контейнер рядом с коллектором
            --job)
                [ $# -ge 2 ] || fatal "option $1 needs a value"
                _job=$2; shift 2 ;;
            # --send — на хосте, после того как каталог запуска вернулся: dbtun-prep и ключ — здесь, не в контейнере
            --send) SEND=1; shift ;;
            --keep-raw) KEEP_RAW=1; shift ;;
            --allow-http) ALLOW_HTTP=1; shift ;;
            *)
                _args[${#_args[@]}]=$1; shift ;;
        esac
    done
    case "$_name" in ''|-*) fatal "--$_engine needs a container name" ;; esac
    if [ -z "$_user" ]; then
        case "$_dbms" in oracle) _user=oracle ;; *) _user=postgres ;; esac
    fi
    # DBTUN_DOCKER — команда вместо docker или podman (например, "sudo docker"); слова разделяются пробелами
    _E=${DBTUN_DOCKER:-$_engine}
    command -v "${_E%% *}" >/dev/null 2>&1 || fatal "${_E%% *} not found: run this on the host where container $_name runs"
    _st=$($_E inspect -f '{{.State.Running}}' "$_name" 2>&1) || fatal "$_engine: no container $_name ($_st)"
    [ "$_st" = true ] || fatal "container $_name is not running"
    $_E exec "$_name" sh -c 'command -v bash' >/dev/null 2>&1 ||
        fatal "no bash in container $_name: the collector needs it — collect from the host over the network (--connect), see «База в контейнере» in the guide"
    $_E exec -u "$_user" "$_name" true >/dev/null 2>&1 ||
        fatal "container $_name has no user $_user: give --exec-user (the database OS user in the container)"

    # PostgreSQL без --connect: сокет внутри контейнера, роль — POSTGRES_USER официального образа (иначе postgres)
    if [ "$_dbms" = postgres ] && [ $_connect = 0 ]; then
        _pgu=$($_E exec "$_name" printenv POSTGRES_USER 2>/dev/null | head -n 1)
        _pgu=$(printf '%s' "${_pgu:-postgres}" | sed -e 's/\\/\\\\/g' -e "s/'/\\\\'/g")
        _args=(--connect "user='$_pgu' dbname=postgres" "${_args[@]}")
    fi

    _d=$($_E exec -u "$_user" "$_name" mktemp -d /tmp/dbtun-collect.XXXXXX 2>/dev/null)
    case "$_d" in /tmp/dbtun-collect.*) ;; *) fatal "cannot create a temporary directory in $_name:/tmp" ;; esac
    trap '$_E exec -u 0 "$_name" rm -rf "$_d" >/dev/null 2>&1' EXIT
    trap 'exit 130' INT TERM
    log "container: $_engine $_name, user $_user, temporary $_d (removed at the end)"
    $_E cp "$HERE/." "$_name:$_d/collector" >/dev/null || fatal "cannot copy the collector into $_name"
    $_E exec -u "$_user" "$_name" mkdir "$_d/runs" || fatal "cannot create $_d/runs in $_name"
    if [ -n "$_job" ]; then
        [ -f "$_job" ] || fatal "job file not found: $_job"
        $_E cp "$_job" "$_name:$_d/job.json" >/dev/null || fatal "cannot copy the job into $_name"
        $_E exec -u 0 "$_name" chmod 644 "$_d/job.json" >/dev/null 2>&1
        _args[${#_args[@]}]=--job
        _args[${#_args[@]}]="$_d/job.json"
    fi

    # пароли и пределы — по имени, значение docker берёт из окружения (в аргументах команды их не видно)
    _envs=(-e "DBTUN_RUNTIME=$_engine")
    for _v in DBTUN_PASSWORD PGPASSWORD PGCONNECT_TIMEOUT DBTUN_TIMEOUT_CAP DBTUN_ASH_INTERVAL; do
        if eval "[ -n \"\${$_v+x}\" ]"; then
            _envs[${#_envs[@]}]=-e
            _envs[${#_envs[@]}]=$_v
        fi
    done
    $_E exec "${_envs[@]}" -u "$_user" -w "$_d" "$_name" bash "$_d/collector/collect.sh" --out "$_d/runs" "${_args[@]}"
    _rc=$?

    _run=$($_E exec "$_name" sh -c "ls -d $_d/runs/dbtun-run-* 2>/dev/null" | tail -n 1)
    if [ -n "$_run" ]; then
        mkdir -p "$_out" || fatal "cannot create $_out"
        _base=${_run##*/}
        [ ! -e "$_out/$_base" ] || fatal "$_out/$_base already exists on this host"
        $_E cp "$_name:$_run" "$_out/$_base" || fatal "cannot copy $_run from $_name to $_out"
        _abs=$(cd "$_out" && pwd)/$_base
        log "run directory on this host: $_abs"
        if [ "$SEND" = 1 ]; then
            send_run "$_abs" $_rc
            return $?
        fi
        log "next: dbtun-prep pack $_abs   (the key and the name map stay on this host)"
    fi
    return $_rc
}
