# os.rel.cron_jobs: задания cron и таймеры systemd, похожие на бэкап. Текст команды и скрипта не уходит — только признаки.

# CRON_PARSE: строки crontab -> "источник<US>пользователь<US>расписание<US>команда"; sys=1 — формат с полем пользователя
CRON_PARSE='
/^[ \t]*(#|$)/ { next }
/^[ \t]*[A-Za-z_][A-Za-z0-9_]*[ \t]*=/ { next }
{
    line = $0
    sub(/^[ \t]+/, "", line)
    n = (line ~ /^@/) ? 1 : 5
    sched = ""
    for (i = 1; i <= n; i++) {
        if (!match(line, /^[^ \t]+/)) next
        sched = sched (i > 1 ? " " : "") substr(line, 1, RLENGTH)
        line = substr(line, RLENGTH + 1)
        sub(/^[ \t]+/, "", line)
    }
    u = user
    if (sys) {
        if (!match(line, /^[^ \t]+/)) next
        u = substr(line, 1, RLENGTH)
        line = substr(line, RLENGTH + 1)
        sub(/^[ \t]+/, "", line)
    }
    if (line != "") print src "\037" u "\037" sched "\037" line
}
'

# TOOLS: инструменты бэкапа в тексте (комментарии пропускаются) -> список через запятую
TOOLS='
/^[ \t]*#/ { next }
{
    n = split(tolower($0), w, /[^a-z0-9_.\/-]+/)
    for (i = 1; i <= n; i++) {
        t = w[i]
        sub(/.*\//, "", t)
        sub(/^pg_probackup-[0-9]+$/, "pg_probackup", t)
        if (t ~ /^(rman|expdp|exp|tar|rsync|cp|dd|cpio|scp|pg_dump|pg_dumpall|pg_basebackup|pgbackrest|wal-g|barman|barman-cloud-backup|pg_probackup|pg_receivewal)$/ && !(t in seen)) { seen[t] = 1; o = o (o == "" ? "" : ",") t }
    }
}
END { print o }
'

# PASS: пароль в командной строке (user/pass@alias, sqlplus user/pass, userid=user/pass, password=, identified by)
PASS='
BEGIN {
    c = "[ \t" q "\"=]"
    r1 = "(^|" c ")[a-z][a-z0-9_$#]*/[^ \t/@" q "\"]+@[a-z0-9]"
    r2 = "(sqlplus|rman|expdp|exp|impdp|imp|sqlldr|dgmgrl|connect|conn)( +-[a-z]+)* +[a-z][a-z0-9_$#]*/[^ \t/@" q "\";]+([ \t" q "\";]|$)"
    r3 = "(userid|target|catalog|auxiliary)( *= *| +)[a-z][a-z0-9_$#]*/[^ \t/@]"
    r4 = "(password *[=:] *|identified +by +)[^ \t$]"
    r5 = "(^|[ \t;" q "\"])pgpassword *= *[^ \t$]"
    r6 = "postgres(ql)?://[^:/@ \t]+:[^@ \t]+@"
}
/^[ \t]*#/ { next }
{ l = tolower($0); if (l ~ r1 || l ~ r2 || l ~ r3 || l ~ r4 || l ~ r5 || l ~ r6) hit = 1 }
END { print (hit ? "true" : "false") }
'

# DBFILES: текст упоминает каталог файлов базы (сам каталог, файл в нём или родительский каталог)
DBFILES='
BEGIN { n = split(dirs, D, "\037") }
{
    m = split($0, w, /[ \t;&|()=:"]+/)
    for (j = 1; j <= m; j++) {
        t = w[j]
        if (t !~ /^\/./) continue
        sub(/[\/*]+$/, "", t)
        if (length(t) < 2) continue
        for (i = 1; i <= n; i++)
            if (D[i] != "" && (index(D[i] "/", t "/") == 1 || index(t, D[i] "/") == 1)) { hit = 1; exit }
    }
}
END { print (hit ? "true" : "false") }
'

# script_of COMMAND — скрипт, который запускает команда: первый *.sh, *.ksh, *.bash или абсолютный путь с именем
# про бэкап; ./x.sh после «cd каталог» — от этого каталога
script_of() {
    printf '%s\n' "$1" | awk -v q="'" '{
        n = split($0, w, /[ \t;&|()]+/)
        for (i = 1; i <= n; i++) {
            t = w[i]
            gsub("[\"" q "]", "", t)
            if (t == "cd" && i < n) { cd = w[i + 1]; continue }
            # цель перенаправления вывода (> файл) и файлы данных выгрузок — не скрипт
            if (i > 1 && w[i - 1] ~ /^[0-9]*>>?$/) continue
            if (t ~ /^[0-9]*>>?\//) continue
            if (t ~ /\.(dump|dmp|gz|bz2|xz|zst|tar|tgz|sql|bak|log|out)$/) continue
            b = t; sub(/.*\//, "", b); sub(/-[0-9]+$/, "", b)      # сам инструмент бэкапа — не скрипт
            if (b ~ /^(pg_probackup|pgbackrest|wal-g|pg_dump|pg_dumpall|pg_basebackup|rman|expdp|exp|barman)$/) continue
            if (t !~ /\.(sh|ksh|bash)$/ && i > 1 && w[i - 1] ~ /^-/) continue    # аргумент ключа (-B каталог) — не скрипт
            if (t ~ /\.(sh|ksh|bash)$/ || (t ~ /^\// && t ~ /(backup|bkp|dump|rman|exp)[^\/]*$/)) {
                if (t ~ /^\.\// && cd != "") t = cd "/" substr(t, 3)
                print t
                exit
            }
        }
    }'
}

analyze() {
    src=$1; user=$2; sched=$3; cmd=$4
    script=''
    case "$src" in
        cron.hourly|cron.daily|cron.weekly|cron.monthly) script=$cmd ;;
        *) script=$(script_of "$cmd") ;;
    esac
    readable=''
    if [ -n "$script" ] && [ -f "$R$script" ] && [ -r "$R$script" ] && [ "$(wc -c < "$R$script")" -le 1048576 ]; then
        readable=1
    fi
    tools=$(printf '%s\n' "$cmd" | awk "$TOOLS")
    stools=''
    bmode=false
    pass=$(printf '%s\n' "$cmd" | awk -v q="'" "$PASS")
    if [ -n "$readable" ]; then
        stools=$(awk "$TOOLS" "$R$script")
        awk '!/^[ \t]*#/' "$R$script" | grep -qiE 'begin[[:space:]]+backup|pg_(start|backup_start)_?backup|pg_backup_start' && bmode=true
        [ "$(awk -v q="'" "$PASS" "$R$script")" = true ] && pass=true
    fi
    dbf=false
    if [ -n "$DBDIRS" ]; then
        if [ -n "$readable" ]; then
            dbf=$({ printf '%s\n' "$cmd"; cat "$R$script"; } | awk -v dirs="$DBDIRS" "$DBFILES")
        else
            dbf=$(printf '%s\n' "$cmd" | awk -v dirs="$DBDIRS" "$DBFILES")
        fi
    fi
    if [ -z "$tools$stools" ] && [ "$pass" != true ]; then
        case "$(printf '%s %s' "$cmd" "$script" | tr 'A-Z' 'a-z')" in
            *backup*|*bkp*|*dump*|*rman*|*export*) stools='?' ;;
            *) return 0 ;;
        esac
    fi
    emit "$src" "$user" "$(printf '%s' "$sched" | tr -c '0-9A-Za-z*/,@ :.~=;-' '?' | cut -c 1-64)" "$tools" "$script" \
        "$stools" "$dbf" "$bmode" "$pass"
}

# --- Таймеры systemd: включённые (ссылка в *.wants), файлы юнитов читаются напрямую — без systemd и без root ----------

# UNIT_PARSE: файл юнита -> "Секция.Ключ<US>значение"; строки с «\» в конце склеиваются, комментарии — # и ;
UNIT_PARSE='
{
    line = $0
    sub(/\r$/, "", line)
    if (cont != "") { line = cont " " line; cont = "" }
    else if (line ~ /^[ \t]*[#;]/) next
    if (line ~ /\\$/) { cont = substr(line, 1, length(line) - 1); next }
    if (line ~ /^[ \t]*\[/) { sec = line; gsub(/[ \t]|\[|\]/, "", sec); next }
    i = index(line, "=")
    if (!i) next
    k = substr(line, 1, i - 1); gsub(/^[ \t]+|[ \t]+$/, "", k)
    v = substr(line, i + 1); gsub(/^[ \t]+|[ \t]+$/, "", v)
    print sec "." k "\037" v
}
'
SD_SYSTEM='/etc/systemd/system /run/systemd/system /usr/local/lib/systemd/system /usr/lib/systemd/system /lib/systemd/system'

# unit_find ИМЯ КАТАЛОГ… — файл юнита по пути поиска systemd (первый найденный) в UNIT, дополнения ИМЯ.d/*.conf всех
# каталогов — в DROPINS (по строке, от низшего приоритета к высшему: более позднее значение перекрывает)
unit_find() {
    _uf_n=$1
    shift
    UNIT=''
    DROPINS=''
    _uf_rev=''
    for _uf_d in "$@"; do
        if [ -z "$UNIT" ] && [ -f "$R$_uf_d/$_uf_n" ] && [ -r "$R$_uf_d/$_uf_n" ]; then UNIT="$R$_uf_d/$_uf_n"; fi
        _uf_rev="$_uf_d $_uf_rev"
    done
    [ -n "$UNIT" ] || return 1
    for _uf_d in $_uf_rev; do
        for _uf_c in "$R$_uf_d/$_uf_n.d"/*.conf; do
            [ -f "$_uf_c" ] && [ -r "$_uf_c" ] && DROPINS="$DROPINS$_uf_c
"
        done
    done
    return 0
}

# unit_dump — разобранные строки UNIT и DROPINS по порядку
unit_dump() {
    { printf '%s\n' "$UNIT"; printf '%s' "$DROPINS"; } | while IFS= read -r _ud_f; do
        [ -n "$_ud_f" ] && [ -r "$_ud_f" ] && awk "$UNIT_PARSE" "$_ud_f"
    done
}

# timer_units ИСТОЧНИК ПОЛЬЗОВАТЕЛЬ "КАТАЛОГ…" ССЫЛКА… — по включённым таймерам строки "источник<US>пользователь<US>
# расписание<US>команда" для каждого ExecStart службы таймера (Unit= или одноимённой .service); пользователь —
# User= службы, иначе ПОЛЬЗОВАТЕЛЬ
timer_units() {
    _tu_src=$1
    _tu_usr=$2
    _tu_dirs=$3
    shift 3
    _tu_seen=' '
    for _tu_l in "$@"; do
        [ -e "$_tu_l" ] || [ -L "$_tu_l" ] || continue
        _tu_t=${_tu_l##*/}
        case "$_tu_seen" in *" $_tu_t "*) continue ;; esac
        _tu_seen="$_tu_seen$_tu_t "
        unit_find "$_tu_t" $_tu_dirs || continue
        _tu_sched=$(unit_dump | awk -F"$US" '$1 ~ /^Timer\.On/ && $2 != "" {
            k = substr($1, 7); o = o (o == "" ? "" : "; ") (k == "OnCalendar" ? $2 : k "=" $2) } END { print o }')
        _tu_svc=$(unit_dump | awk -F"$US" '$1 == "Timer.Unit" && $2 != "" { u = $2 } END { print u }')
        [ -n "$_tu_svc" ] || _tu_svc="${_tu_t%.timer}.service"
        unit_find "$_tu_svc" $_tu_dirs || continue
        _tu_run=$(unit_dump | awk -F"$US" '$1 == "Service.User" && $2 != "" { u = $2 } END { print u }')
        [ -n "$_tu_run" ] || _tu_run=$_tu_usr
        unit_dump | awk -F"$US" '$1 == "Service.ExecStart" { if ($2 == "") n = 0; else v[++n] = $2 }
            END { for (i = 1; i <= n; i++) print v[i] }' | while IFS= read -r _tu_cmd; do
            _tu_cmd=$(printf '%s' "$_tu_cmd" | sed 's/^[-@:+!]*//')
            printf '%s%s%s%s%s%s%s\n' "$_tu_src" "$US" "$_tu_run" "$US" "$_tu_sched" "$US" "$_tu_cmd"
        done
    done
}

# timers — системные таймеры (ссылки в /etc/systemd/system/*.wants) и пользовательские (~/.config/systemd/user/*.wants
# домашних каталогов из /etc/passwd; работают без входа пользователя только с linger)
timers() {
    timer_units systemd root "$SD_SYSTEM" "$R"/etc/systemd/system/*.wants/*.timer
    awk -F: '$6 ~ /^\/./ { print $1 ":" $6 }' "$R/etc/passwd" 2>/dev/null | sort -u -t: -k2,2 | while IFS=: read -r _t_u _t_h; do
        [ -d "$R$_t_h/.config/systemd/user" ] || continue
        timer_units systemd-user "$_t_u" "$_t_h/.config/systemd/user /etc/systemd/user /usr/lib/systemd/user" \
            "$R$_t_h"/.config/systemd/user/*.wants/*.timer
    done
}

check() {
    me=$(id -un)
    if [ "$DBMS" = postgres ]; then
        DBDIRS=$(db_dirs pgdata pgwal tablespace | tr '\n' "$US")
    else
        DBDIRS=$(db_dirs datafile redo control | tr '\n' "$US")
    fi
    {
        [ -r "$R/etc/crontab" ] && awk -v src=crontab -v sys=1 -v user=root "$CRON_PARSE" "$R/etc/crontab"
        for cf in "$R"/etc/cron.d/*; do
            [ -f "$cf" ] && [ -r "$cf" ] && awk -v src=cron.d -v sys=1 -v user=root "$CRON_PARSE" "$cf"
        done
        done_user=''
        if [ -z "$R" ] && command -v crontab >/dev/null 2>&1; then
            ct=$(crontab -l 2>/dev/null) && done_user=$me
            [ -n "$ct" ] && printf '%s\n' "$ct" | awk -v src=user -v sys=0 -v user="$me" "$CRON_PARSE"
        fi
        seen_cf=' '
        for cf in "$R"/var/spool/cron/* "$R"/var/spool/cron/crontabs/* "$R"/etc/crontabs/*; do
            [ -f "$cf" ] && [ -r "$cf" ] || continue
            u=${cf##*/}
            [ "$u" = "$done_user" ] && continue
            # один файл по двум путям (в Alpine /var/spool/cron/crontabs — ссылка на /etc/crontabs) — один раз
            rp=$(readlink -f "$cf" 2>/dev/null || printf '%s' "$cf")
            case "$seen_cf" in *" $rp "*) continue ;; esac
            seen_cf="$seen_cf$rp "
            awk -v src=spool -v sys=0 -v user="$u" "$CRON_PARSE" "$cf"
        done
        for per in hourly daily weekly monthly; do
            for cf in "$R"/etc/cron.$per/*; do
                [ -f "$cf" ] && [ -r "$cf" ] || continue
                printf 'cron.%s%sroot%s@%s%s%s\n' "$per" "$US" "$US" "$per" "$US" "${cf#"$R"}"
            done
        done
        timers
    } | while IFS="$US" read -r src user sched cmd; do
        analyze "$src" "$user" "$sched" "$cmd"
    done
    return 0
}
