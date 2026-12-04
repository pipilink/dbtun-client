# dbtun-collector: функции проверок ОС (Linux). bash 3.0+, POSIX-утилиты и GNU coreutils. ТОЛЬКО ЧТЕНИЕ.
# Подключается из lib/os_run.sh перед вариантом проверки (checks/<id>/linux.sh): вариант объявляет функцию check,
# os_run.sh вызывает её и при коде 0 ставит маркер конца. Строки — через emit или awk с $AWK_LIB, формат — как у SQL:
# "R<US>v1<US>v2…<US>", пустое значение = NULL.
#
# Файлы читаются от корня $DBTUN_OS_ROOT (на сервере — пусто, в тестах — дерево с образцами). Каталоги базы
# (файлы данных, redo, FRA, аудит…) — в $DBTUN_PATHS: строки "роль<TAB>каталог" из контекста коллектора.

R=${DBTUN_OS_ROOT:-}
US=$(printf '\037')
TAB=$(printf '\t')

# emit v1 v2 … — строка данных; пустой аргумент — NULL
emit() {
    _e_line='R'
    for _e_v in "$@"; do
        if [ -z "$_e_v" ]; then
            _e_v='\N'
        else
            _e_v=$(printf '%s' "$_e_v" | tr '\t\r\n\037' '    ' | sed 's/\\/\\\\/g')
        fi
        _e_line="$_e_line$US$_e_v"
    done
    printf '%s%s\n' "$_e_line" "$US"
}

# Функции для awk: f(v) — поле с разделителем (обратная косая удваивается, управляющие символы — пробел, "" — NULL),
# row(s) — строка данных из полей f(); scope(a) — класс адреса, как у ora.sec.listener_endpoints.
AWK_LIB='
function f(v,   n, i, p, o) {
    if (v == "") return "\\N\037"
    n = split(v, p, "\\")
    o = p[1]
    for (i = 2; i <= n; i++) o = o "\\\\" p[i]
    gsub(/[\t\r\037]/, " ", o)
    return o "\037"
}
function row(s) { print "R\037" s }
function scope(a,   l) {
    l = tolower(a)
    if (a == "") return ""
    if (a == "0.0.0.0" || a == "::" || a == "*") return "ANY"
    if (a ~ /^\*\./) return "DOMAIN"
    if (l == "localhost" || a ~ /^127\./ || a == "::1") return "LOOPBACK"
    if (a ~ /^10\./ || a ~ /^192\.168\./ || a ~ /^172\.(1[6-9]|2[0-9]|3[01])\./ || a ~ /^169\.254\./ || l ~ /^(fe80|fc|fd)[0-9a-f]*:/) return "PRIVATE"
    if (a ~ /^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$/ || index(a, ":") > 0) return "PUBLIC"
    return "NAME"
}
'

# safe_enum S — значение для колонки enum: только латиница, цифры и « ._()/:,+-», не длиннее 64
safe_enum() {
    printf '%s' "$1" | tr -c 'A-Za-z0-9 ._()/:,+-' '?' | cut -c 1-64
}

# db_dirs ROLE… — каталоги базы этих ролей из $DBTUN_PATHS (без повторов, без завершающей «/»)
db_dirs() {
    [ -n "${DBTUN_PATHS:-}" ] && [ -r "$DBTUN_PATHS" ] || return 0
    awk -F"$TAB" -v roles=" $* " 'index(roles, " " $1 " ") && $2 ~ /^\// { d = $2; sub(/\/+$/, "", d); if (d == "") d = "/"; if (!(d in seen)) { seen[d] = 1; print d } }' "$DBTUN_PATHS"
}

# tns_dir — каталог listener.ora и sqlnet.ora: TNS_ADMIN, домашний каталог базы только на чтение (orabasetab, 18c+)
# или $ORACLE_HOME/network/admin. Результат — TNS_DIR и TNS_SRC.
tns_dir() {
    TNS_DIR=''
    TNS_SRC=''
    if [ -n "${TNS_ADMIN:-}" ]; then
        TNS_DIR=${TNS_ADMIN%/}
        TNS_SRC=tns_admin
        return 0
    fi
    [ -n "${ORACLE_HOME:-}" ] || return 0
    _t_home=${ORACLE_HOME%/}
    if [ -r "$R$_t_home/install/orabasetab" ]; then
        _t_ro=$(awk -F: -v h="$_t_home" '$1 == h && $4 == "Y" { print $2 "/homes/" $3; exit }' "$R$_t_home/install/orabasetab")
        if [ -n "$_t_ro" ]; then
            TNS_DIR="$_t_ro/network/admin"
            TNS_SRC=readonly_home
            return 0
        fi
    fi
    TNS_DIR="$_t_home/network/admin"
    TNS_SRC=oracle_home
}

# os_user UID — имя пользователя ОС по /etc/passwd (нет — сам UID)
os_user() {
    _u=$(awk -F: -v u="$1" '$3 == u { print $1; exit }' "$R/etc/passwd" 2>/dev/null)
    [ -n "$_u" ] && printf '%s' "$_u" || printf '%s' "$1"
}

# mtime_iso FILE — время изменения файла по часам сервера, YYYY-MM-DDTHH:MI:SS
mtime_iso() {
    _m=$(stat -L -c %Y "$1" 2>/dev/null) || return 0
    date -d "@$_m" '+%Y-%m-%dT%H:%M:%S' 2>/dev/null
}

# NET_PARSE — awk-разбор файла Oracle Net (listener.ora, sqlnet.ora): записи «ИМЯ = значение» с вложенными скобками
# и переносами строк, комментарии «#». Выход — строки "имя<US>значение" (значение без лишних пробелов, имя
# в верхнем регистре).
NET_PARSE='
function flush() {
    if (name != "") { v = val; gsub(/[ \t]+/, " ", v); sub(/^ /, "", v); sub(/ $/, "", v); print toupper(name) "\037" v }
    name = ""; val = ""
}
function depth_of(s,   t, o, c) { t = s; o = gsub(/\(/, "(", t); c = gsub(/\)/, ")", t); return o - c }
{
    line = $0
    sub(/#.*/, "", line)
    gsub(/\r/, "", line)
    if (line ~ /^[ \t]*$/) next
    if (depth <= 0 && line ~ /^[ \t]*[A-Za-z][A-Za-z0-9_.]*[ \t]*=/) {
        flush()
        i = index(line, "=")
        name = substr(line, 1, i - 1); gsub(/[ \t]/, "", name)
        rest = substr(line, i + 1)
        depth = 0
    } else {
        rest = line
    }
    val = val " " rest
    depth += depth_of(rest)
}
END { flush() }
'

# NET_LIB — функции awk для разобранных записей Oracle Net (добавляются к $AWK_LIB):
#   groups(s, key, out) — подстроки "(KEY = …)" со сбалансированными скобками в out[1..n], возвращает n;
#   kv(g, key) — значение "(KEY = значение)" внутри группы;
#   lparam(key) — параметр listener.ora, которому принадлежит ключ: ADMIN_RESTRICTIONS для
#   ADMIN_RESTRICTIONS_LISTENER (имя listener — после «_»); не параметр — "".
NET_LIB='
function groups(s, key, out,   u, n, p, i, d, c) {
    n = 0
    u = toupper(s)
    while ((p = match(u, "\\(" key " ?=")) > 0) {
        d = 0
        for (i = p; i <= length(s); i++) {
            c = substr(s, i, 1)
            if (c == "(") d++
            else if (c == ")") { d--; if (d == 0) break }
        }
        out[++n] = substr(s, p, i - p + 1)
        s = substr(s, i + 1)
        u = toupper(s)
    }
    return n
}
function kv(g, key,   u, p, s, e, v) {
    u = toupper(g)
    p = match(u, "\\(" key " ?= ?")
    if (!p) return ""
    s = substr(g, p + RLENGTH)
    e = index(s, ")")
    v = (e > 0) ? substr(s, 1, e - 1) : s
    gsub(/^ +| +$/, "", v)
    return v
}
function lparam(key,   i, best) {
    if (!lp_n) lp_n = split("ADMIN_RESTRICTIONS ADR_BASE ALLOW_MULTIPLE_REDIRECTS CONNECTION_RATE CRS_NOTIFICATION " \
        "DEDICATED_THROUGH_BROKER DEFAULT_SERVICE DIAG_ADR_ENABLED DYNAMIC_REGISTRATION ENABLE_EXADIRECT " \
        "ENABLE_GLOBAL_DYNAMIC_ENDPOINT FIREWALL INBOUND_CONNECT_TIMEOUT LOCAL_REGISTRATION_ADDRESS LOG_DIRECTORY " \
        "LOG_FILE LOGGING MAX_ALL_CONNECTIONS MAX_REG_CONNECTIONS PASSWORDS RATE_LIMIT REGISTRATION_EXCLUDED_NODES " \
        "REGISTRATION_INVITED_NODES REMOTE_REGISTRATION_ADDRESS SAVE_CONFIG_ON_STOP SECURE_CONTROL SECURE_PROTOCOL " \
        "SECURE_REGISTER SERVICE_RATE SSL_CLIENT_AUTHENTICATION STARTUP_WAIT_TIME SUBSCRIBE_FOR_NODE_DOWN_EVENT " \
        "TRACE_DIRECTORY TRACE_FILE TRACE_FILELEN TRACE_FILENO TRACE_LEVEL TRACE_TIMESTAMP USE_SID_AS_SERVICE " \
        "VALID_NODE_CHECKING_REGISTRATION WALLET_LOCATION", LP, " ")
    best = ""
    for (i = 1; i <= lp_n; i++)
        if ((key == LP[i] || index(key, LP[i] "_") == 1) && length(LP[i]) > length(best)) best = LP[i]
    return best
}
'

# --- PostgreSQL ------------------------------------------------------------------------------------------------------
# DBTUN_DBMS — oracle | postgres (ставит collect.sh): проверки ОС, общие для обеих СУБД, выбирают роли каталогов,
# процесс экземпляра и инструменты по ней.
DBMS=${DBTUN_DBMS:-oracle}

# JSON_FLAT — awk: JSON на входе -> строки "путь<US>значение" для каждого скалярного значения; путь — .ключ и [n]
# (".[0].backup[2].timestamp.stop"), строки раскрыты (\n, \t — пробел; \uXXXX — «?»), null — пустое значение.
# Хватает для вывода pgbackrest info, wal-g backup-list и pg_probackup show (без jq и python на сервере).
JSON_FLAT='
function cur() { if (d == 0) return ""; return (T[d] == "o") ? P[d] "." K[d] : P[d] "[" N[d] "]" }
function str(   s, ch) {
    s = ""; i++
    while (i <= n) {
        ch = substr(buf, i, 1)
        if (ch == "\\") {
            i++; ch = substr(buf, i, 1)
            if (ch == "u") { s = s "?"; i += 5; continue }
            if (ch == "n" || ch == "t" || ch == "r" || ch == "b" || ch == "f") ch = " "
            s = s ch; i++; continue
        }
        if (ch == "\"") { i++; return s }
        s = s ch; i++
    }
    return s
}
{ buf = buf $0 "\n" }
END {
    n = length(buf); i = 1; d = 0
    while (i <= n) {
        c = substr(buf, i, 1)
        if (c == "{" || c == "[") { p = cur(); d++; T[d] = (c == "{") ? "o" : "a"; P[d] = p; N[d] = 0; W[d] = (c == "{") ? "k" : "v"; i++; continue }
        if (c == "}" || c == "]") { if (d > 0) d--; i++; continue }
        if (c == ",") { if (T[d] == "o") W[d] = "k"; else N[d]++; i++; continue }
        if (c == ":") { W[d] = "v"; i++; continue }
        if (c == " " || c == "\t" || c == "\r" || c == "\n") { i++; continue }
        if (c == "\"") { v = str(); if (T[d] == "o" && W[d] == "k") K[d] = v; else print cur() "\037" v; continue }
        j = i
        while (j <= n && index(",}] \t\r\n", substr(buf, j, 1)) == 0) j++
        v = substr(buf, i, j - i)
        if (v == "null") v = ""
        print cur() "\037" v
        i = j
    }
}
'

# INI_FLAT — awk: файл INI (pgbackrest.conf) -> "секция<US>ключ<US>значение"; комментарии # и ;, ключ без пробелов
INI_FLAT='
/^[ \t]*[#;]/ || /^[ \t]*$/ { next }
/^[ \t]*\[/ { sec = $0; gsub(/^[ \t]*\[|\][ \t]*$/, "", sec); next }
{
    i = index($0, "=")
    if (!i) next
    k = substr($0, 1, i - 1); gsub(/^[ \t]+|[ \t]+$/, "", k)
    v = substr($0, i + 1); gsub(/^[ \t]+|[ \t]+$/, "", v)
    print sec "\037" k "\037" v
}
'

# t60 COMMAND… — команда с пределом 60 с (если есть timeout)
t60() {
    if command -v timeout >/dev/null 2>&1; then timeout 60 "$@"; else "$@"; fi
}

# pgbr_conf — строки INI_FLAT всех файлов конфигурации pgBackRest: PGBACKREST_CONFIG или /etc/pgbackrest/pgbackrest.conf,
# /etc/pgbackrest.conf; дополнения conf.d/*.conf
pgbr_conf() {
    _pc_main=${PGBACKREST_CONFIG:-}
    if [ -z "$_pc_main" ]; then
        for _pc_f in /etc/pgbackrest/pgbackrest.conf /etc/pgbackrest.conf; do
            [ -r "$R$_pc_f" ] && { _pc_main=$_pc_f; break; }
        done
    fi
    [ -n "$_pc_main" ] && [ -r "$R$_pc_main" ] && awk "$INI_FLAT" "$R$_pc_main"
    for _pc_f in "$R${PGBACKREST_CONFIG_INCLUDE_PATH:-/etc/pgbackrest/conf.d}"/*.conf; do
        [ -r "$_pc_f" ] && awk "$INI_FLAT" "$_pc_f"
    done
}

# PGBR_REPOS — awk по строкам pgbr_conf: "repo<US>type<US>path<US>retention_full<US>cipher<US>host" для каждого repoN
# (старые имена repo-path, repo-type, retention-full, repo-cipher-type — repo1); тип по умолчанию posix, путь —
# /var/lib/pgbackrest; секции команд ([global:archive-push]) не в счёт
PGBR_REPOS='
BEGIN { FS = "\037" }
$1 ~ /:/ { next }
{
    k = $2; v = $3
    if (k ~ /^(repo-path|repo-type|retention-full|repo-cipher-type|repo-host)$/) k = "repo1-" substr(k, index(k, "-") + 1)
    sub(/^repo1-repo-/, "repo1-", k)
    if (!match(k, /^repo[0-9]+-/)) next
    r = substr(k, 5, RLENGTH - 5); o = substr(k, RLENGTH + 1)
    seen[r] = 1
    if (o == "type") ty[r] = v
    else if (o == "path") pa[r] = v
    else if (o == "retention-full") rf[r] = v
    else if (o == "cipher-type") ci[r] = (v != "none") ? "true" : "false"
    else if (o == "host") ho[r] = v
}
END {
    for (r in seen) {
        t = (r in ty) ? ty[r] : "posix"
        printf "%s\037%s\037%s\037%s\037%s\037%s\n", r, t, (r in pa) ? pa[r] : "/var/lib/pgbackrest", rf[r], (r in ci) ? ci[r] : "false", ho[r]
    }
}
'

# probackup_catalogs — каталоги pg_probackup: BACKUP_PATH и -B/--backup-path из заданий cron, которые видны
probackup_catalogs() {
    {
        [ -n "${BACKUP_PATH:-}" ] && printf '%s\n' "$BACKUP_PATH"
        if [ -z "$R" ] && command -v crontab >/dev/null 2>&1; then crontab -l 2>/dev/null; fi
        for _pb_f in "$R/etc/crontab" "$R"/etc/cron.d/* "$R"/var/spool/cron/* "$R"/var/spool/cron/crontabs/* \
                     "$R"/etc/crontabs/*; do
            [ -f "$_pb_f" ] && [ -r "$_pb_f" ] && cat "$_pb_f"
        done
    } 2>/dev/null | awk '/pg_probackup/ && !/^[ \t]*#/ {
        n = split($0, w, /[ \t]+/)
        for (i = 1; i <= n; i++) {
            if ((w[i] == "-B" || w[i] == "--backup-path") && i < n) print w[i + 1]
            else if (w[i] ~ /^--backup-path=/) print substr(w[i], 15)
        }
        next
    } /^\// { print }' | tr -d '"'"'" | awk '/^\// && !seen[$0]++'
}

# backup_dirs — "инструмент<TAB>каталог" локальных хранилищ бэкапов PostgreSQL: репозитории pgBackRest posix без
# repoN-host, каталоги pg_probackup, WALG_FILE_PREFIX из ~/.walg.json
backup_dirs() {
    if command -v pgbackrest >/dev/null 2>&1 || [ -n "$R" ]; then
        pgbr_conf | awk "$PGBR_REPOS" | awk -F"$US" '$2 == "posix" && $6 == "" && $3 ~ /^\// { print "pgbackrest\t" $3 }'
    fi
    probackup_catalogs | awk '{ print "pg_probackup\t" $0 }'
    _bd_walg="$R${HOME:-/nonexistent}/.walg.json"
    if [ -r "$_bd_walg" ]; then
        awk "$JSON_FLAT" "$_bd_walg" | awk -F"$US" '$1 == ".WALG_FILE_PREFIX" && $2 ~ /^\// { print "wal-g\t" $2 }'
    fi
}
