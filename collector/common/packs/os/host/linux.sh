# os.inv.host: паспорт сервера базы — одна строка

mem() { awk -v k="$1:" '$1 == k { printf "%.0f", $2 * ($3 == "kB" ? 1024 : 1); exit }' "$R/proc/meminfo"; }
vmstat() { awk -v k="$1" '$1 == k { print $2; exit }' "$R/proc/vmstat" 2>/dev/null; }
# lim FILE "Max open files" soft|hard — лимит из /proc/<pid>/limits; unlimited — -1
lim() {
    [ -n "$1" ] && [ -r "$1" ] || return 0
    awk -v k="$2" -v w="$3" 'index($0, k) == 1 { s = substr($0, length(k) + 1); split(s, a, " ")
        v = (w == "soft") ? a[1] : a[2]; if (v == "unlimited") v = -1; print v; exit }' "$1"
}

check() {
    [ -r "$R/proc/meminfo" ] || { echo "cannot read /proc/meminfo" >&2; return 5; }
    name=$(awk -F= '$1 == "PRETTY_NAME" { gsub(/"/, "", $2); print $2; exit }' "$R/etc/os-release" 2>/dev/null)
    [ -n "$name" ] || name=$(head -n 1 "$R/etc/redhat-release" 2>/dev/null)
    cont=false
    if [ -f "$R/.dockerenv" ] || [ -f "$R/run/.containerenv" ] || \
       grep -qE 'docker|kubepods|containerd|lxc|libpod' "$R/proc/1/cgroup" 2>/dev/null; then
        cont=true
    fi
    thp=/sys/kernel/mm/transparent_hugepage
    [ -r "$R$thp/enabled" ] || thp=/sys/kernel/mm/redhat_transparent_hugepage
    thp_en=$(sed -n 's/.*\[\([a-z]*\)\].*/\1/p' "$R$thp/enabled" 2>/dev/null)
    thp_df=$(sed -n 's/.*\[\([a-z+]*\)\].*/\1/p' "$R$thp/defrag" 2>/dev/null)
    up=$(awk '{ printf "%d", $1 }' "$R/proc/uptime" 2>/dev/null)
    cpus=$(grep -c '^processor' "$R/proc/cpuinfo" 2>/dev/null)
    # процесс экземпляра — Oracle: pmon, PostgreSQL: postmaster (первая строка postmaster.pid каталога данных); его
    # лимиты наследуют все процессы экземпляра
    limf=''
    oomf=''
    if [ "$DBMS" = postgres ]; then
        if [ -z "$R" ]; then
            for d in $(db_dirs pgdata); do
                pid=$(head -n 1 "$d/postmaster.pid" 2>/dev/null)
                case "$pid" in ''|*[!0-9]*) ;; *) limf="/proc/$pid/limits"; oomf="/proc/$pid/oom_score_adj"; break ;; esac
            done
        else
            limf="$R/proc/postmaster/limits"; oomf="$R/proc/postmaster/oom_score_adj"
        fi
    elif [ -z "$R" ]; then
        pid=$(ps -eo pid=,args= 2>/dev/null | awk -v s="ora_pmon_${ORACLE_SID:-}" \
            '$2 == s || (s == "ora_pmon_" && $2 ~ /^ora_pmon_/) { print $1; exit }')
        [ -n "$pid" ] && { limf="/proc/$pid/limits"; oomf="/proc/$pid/oom_score_adj"; }
    else
        limf="$R/proc/pmon/limits"; oomf="$R/proc/pmon/oom_score_adj"
    fi
    oom=''
    [ -n "$oomf" ] && [ -r "$oomf" ] && oom=$(head -n 1 "$oomf" 2>/dev/null)
    emit "$(safe_enum "$name")" "$(safe_enum "$(uname -r)")" "$(safe_enum "$(uname -m)")" "$(id -un)" "$cont" \
        "$cpus" "$(mem MemTotal)" "$(mem SwapTotal)" "$(mem SwapFree)" "$up" "$(vmstat pswpin)" "$(vmstat pswpout)" \
        "$(getconf PAGESIZE 2>/dev/null)" "$(cat "$R/proc/sys/vm/swappiness" 2>/dev/null)" "$thp_en" "$thp_df" \
        "$(mem AnonHugePages)" "$(mem HugePages_Total)" "$(mem HugePages_Free)" "$(mem HugePages_Rsvd)" \
        "$(mem Hugepagesize)" "$(lim "$limf" "Max open files" soft)" "$(lim "$limf" "Max open files" hard)" \
        "$(lim "$limf" "Max processes" soft)" "$(lim "$limf" "Max processes" hard)" \
        "$(cat "$R/proc/sys/vm/overcommit_memory" 2>/dev/null)" "$oom"
    return 0
}
