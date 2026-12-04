# os.rel.pg_backups: бэкапы PostgreSQL по инструментам — pgBackRest (pgbackrest info), WAL-G (wal-g backup-list),
# pg_probackup (pg_probackup show): только команды списка бэкапов; Barman — только признак. Ключи и пароли хранилищ
# не читаются и не выводятся.
#
# Поставщики пишут строки через US: "C<US>16 полей" (хранилище, ошибка) и "B<US>группа<US>ключ сортировки<US>16 полей"
# (бэкап; по группе — стенза и репозиторий — остаются 50 последних). Поля: tool kind stanza repo repo_type repo_dir
# retention_full cipher code backup_type started finished size_bytes stored_bytes status version; время —
# E:<секунды> или U:<YYYY-MM-DD HH:MM:SS>|<смещение от UTC, с>, его и возраст считает shell.

NOW=$(date +%s)

# row ПОЛЕ×16 — строка хранилища или ошибки
row() {
    _rw='C'
    for _rw_v in "$@"; do _rw="$_rw$US$_rw_v"; done
    printf '%s\n' "$_rw"
}

# iso СЕКУНДЫ — время по часам сервера
iso() { [ -n "$1" ] && date -d "@$1" '+%Y-%m-%dT%H:%M:%S' 2>/dev/null; }

# to_epoch E:<секунды> | U:<YYYY-MM-DD HH:MM:SS>|<смещение>
to_epoch() {
    case "$1" in
        E:?*) printf '%s' "${1#E:}" ;;
        U:?*) _te_v=${1#U:}
              _te_e=$(date -u -d "${_te_v%|*}" +%s 2>/dev/null) && printf '%s' $((_te_e - ${_te_v##*|})) ;;
    esac
}

# TIME_U — awk: строка времени (2026-11-24T01:02:03.456Z, 2026-11-24 01:02:03+03, …+03:30) -> U:…|смещение
TIME_U='
function tu(s,   d, rest, sg, h, m) {
    if (s !~ /^[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9][T ][0-9][0-9]:[0-9][0-9]:[0-9][0-9]/) return ""
    d = substr(s, 1, 10) " " substr(s, 12, 8)
    rest = substr(s, 20); sub(/^\.[0-9]+/, "", rest)
    if (rest ~ /^[+-][0-9][0-9]/) {
        sg = substr(rest, 1, 1); h = substr(rest, 2, 2) + 0; m = rest; gsub(/:/, "", m); m = substr(m, 4, 2) + 0
        return "U:" d "|" ((sg == "+") ? 1 : -1) * (h * 3600 + m * 60)
    }
    return "U:" d "|0"
}
function out(f1, f2, f3, f4, f5, f6, f7, f8, f9, f10, f11, f12, f13, f14, f15, f16) {
    return f1 "\037" f2 "\037" f3 "\037" f4 "\037" f5 "\037" f6 "\037" f7 "\037" f8 "\037" f9 "\037" f10 "\037" \
        f11 "\037" f12 "\037" f13 "\037" f14 "\037" f15 "\037" f16
}
'

# --- pgBackRest: стензы и репозитории (тип, путь, срок хранения, шифрование — из конфигурации), бэкапы ---------------
PGBR_ROWS='
BEGIN { FS = "\037"; n = split(ENVIRON["PGBR_REPOS"], L, "\n")
        for (i = 1; i <= n; i++) if (split(L[i], f, "\037") >= 5) {
            RTY[f[1]] = f[2]; RP[f[1]] = (f[2] == "posix" && f[6] == "") ? f[3] : ""; RR[f[1]] = f[4]; RC[f[1]] = f[5] } }
{
    p = $1; v = $2
    if (p !~ /^\[[0-9]+\]\./) next
    s = substr(p, 2, index(p, "]") - 2) + 0; rest = substr(p, index(p, "]") + 2)
    S[s] = 1
    if (rest == "name") NAME[s] = v
    else if (rest == "status.code") CODE[s] = v
    else if (rest ~ /^repo\[[0-9]+\]\./) {
        r = substr(rest, 6, index(rest, "]") - 6) + 0; k = substr(rest, index(rest, "]") + 2)
        if (k == "key") RK[s, r] = v; else if (k == "status.code") RST[s, r] = v
        if (r + 1 > NRP[s]) NRP[s] = r + 1
    } else if (rest ~ /^backup\[[0-9]+\]\./) {
        b = substr(rest, 8, index(rest, "]") - 8) + 0; k = substr(rest, index(rest, "]") + 2)
        if (b + 1 > NB[s]) NB[s] = b + 1
        if (k == "type") BT[s, b] = v
        else if (k == "timestamp.start") BS[s, b] = v
        else if (k == "timestamp.stop") BE[s, b] = v
        else if (k == "info.size") BZ[s, b] = v
        else if (k == "info.repository.delta") BD[s, b] = v
        else if (k == "error") BX[s, b] = v
        else if (k == "database.repo-key") BR[s, b] = v
    }
}
END {
    for (s in S) {
        if (NRP[s] == 0) { RK[s, 0] = 1; NRP[s] = 1 }
        for (r = 0; r < NRP[s]; r++) {
            k = RK[s, r]; c = (RST[s, r] != "" && RST[s, r] != 0) ? RST[s, r] : CODE[s]
            print "C\037" out("pgbackrest", "config", NAME[s], k, (k in RTY) ? RTY[k] : "posix", RP[k], RR[k], RC[k], c, "",
                "", "", "", "", (c == 0) ? "ok" : "error", ver)
        }
        for (b = 0; b < NB[s]; b++) {
            k = (BR[s, b] != "") ? BR[s, b] : 1
            printf "B\037%s|%s\037%012d\037", NAME[s], k, BE[s, b]
            print out("pgbackrest", "backup", NAME[s], k, (k in RTY) ? RTY[k] : "posix", "", "", "", "", BT[s, b],
                "E:" BS[s, b], "E:" BE[s, b], BZ[s, b], BD[s, b], (BX[s, b] == "true") ? "error" : "ok", ver)
        }
    }
}
'

pgbackrest_rows() {
    command -v pgbackrest >/dev/null 2>&1 || return 0
    ver=$(pgbackrest version 2>/dev/null | awk '{ print $2; exit }')
    PGBR_REPOS=$(pgbr_conf | awk "$PGBR_REPOS")
    export PGBR_REPOS
    out=$(t60 pgbackrest --output=json --log-level-file=off --log-level-console=off --log-level-stderr=error info 2>/dev/null)
    rc=$?
    if [ $rc -ne 0 ]; then
        row 'pgbackrest' error '' '' '' '' '' '' "$rc" '' '' '' '' '' error "$ver"
        return 0
    fi
    printf '%s\n' "$out" | awk "$JSON_FLAT" | awk -v ver="$ver" "$TIME_U$PGBR_ROWS"
}

# --- WAL-G: тип хранилища по именам ключей WALG_*_PREFIX (значения ключей доступа не читаются), бэкапы ---------------
WALG_ROWS='
BEGIN { FS = "\037" }
{
    p = $1; v = $2
    if (p !~ /^\[[0-9]+\]\./) next
    b = substr(p, 2, index(p, "]") - 2) + 0; k = substr(p, index(p, "]") + 2)
    if (b + 1 > NB) NB = b + 1
    if (k == "backup_name") NAME[b] = v
    else if (k == "start_time") ST[b] = tu(v)
    else if (k == "finish_time") FI[b] = tu(v)
    else if (k == "time") TM[b] = tu(v)
    else if (k == "uncompressed_size") UZ[b] = v
    else if (k == "compressed_size") CZ[b] = v
}
END {
    for (b = 0; b < NB; b++) {
        e = (FI[b] != "") ? FI[b] : TM[b]; sk = e; sub(/^U:/, "", sk)
        printf "B\037walg\037%s\037", sk
        print out("walg", "backup", "", "", rtype, "", "", "", "", (NAME[b] ~ /_D_/) ? "delta" : "full", ST[b], e,
            UZ[b], CZ[b], "ok", ver)
    }
}
'

walg_rows() {
    command -v wal-g >/dev/null 2>&1 || return 0
    ver=$(wal-g --version 2>/dev/null | awk '{ for (i = 1; i <= NF; i++) if ($i ~ /^v?[0-9]+\.[0-9]+/) { print $i; exit } }')
    conf="${HOME:-/nonexistent}/.walg.json"
    envd=''
    for d in /etc/wal-g.d/env /etc/wal-g/env; do
        [ -d "$R$d" ] && { envd=$d; break; }
    done
    keys=''
    if [ -r "$R$conf" ]; then
        keys=$(awk "$JSON_FLAT" "$R$conf" | awk -F"$US" '{ print substr($1, 2) }')
    elif [ -n "$envd" ]; then
        keys=$(ls "$R$envd" 2>/dev/null)
    fi
    rtype=$(printf '%s\n' "$keys" | awk '/^WALG_S3_PREFIX$/ { t = "s3" } /^WALG_GS_PREFIX$/ { t = "gcs" }
        /^WALG_AZ_PREFIX$/ { t = "azure" } /^WALG_SWIFT_PREFIX$/ { t = "swift" } /^WALG_FILE_PREFIX$/ { t = "file" }
        /^WALG_SSH_PREFIX$/ { t = "ssh" } END { print t }')
    rdir=''
    if [ "$rtype" = file ] && [ -r "$R$conf" ]; then
        rdir=$(awk "$JSON_FLAT" "$R$conf" | awk -F"$US" '$1 == ".WALG_FILE_PREFIX" && $2 ~ /^\// { print $2 }')
    fi
    if [ -n "$envd" ] && command -v envdir >/dev/null 2>&1; then
        out=$(t60 envdir "$envd" wal-g backup-list --json --detail 2>/dev/null)
    else
        out=$(t60 wal-g backup-list --json --detail 2>/dev/null)
    fi
    rc=$?
    if [ $rc -ne 0 ]; then
        row walg error '' '' "$rtype" "$rdir" '' '' "$rc" '' '' '' '' '' error "$ver"
        return 0
    fi
    row walg config '' '' "$rtype" "$rdir" '' '' 0 '' '' '' '' '' ok "$ver"
    printf '%s\n' "$out" | awk "$JSON_FLAT" | awk -v ver="$ver" -v rtype="$rtype" "$TIME_U$WALG_ROWS"
}

# --- pg_probackup: каталоги — BACKUP_PATH и -B из заданий cron; экземпляры и бэкапы ---------------------------------
PROB_ROWS='
BEGIN { FS = "\037" }
{
    p = $1; v = $2
    if (p !~ /^\[[0-9]+\]\./) next
    s = substr(p, 2, index(p, "]") - 2) + 0; rest = substr(p, index(p, "]") + 2)
    S[s] = 1
    if (rest == "instance") NAME[s] = v
    else if (rest ~ /^backups\[[0-9]+\]\./) {
        b = substr(rest, 9, index(rest, "]") - 9) + 0; k = substr(rest, index(rest, "]") + 2)
        if (b + 1 > NB[s]) NB[s] = b + 1
        if (k == "backup-mode") BT[s, b] = tolower(v)
        else if (k == "status") BX[s, b] = tolower(v)
        else if (k == "start-time") BS[s, b] = tu(v)
        else if (k == "end-time") BE[s, b] = tu(v)
        else if (k == "data-bytes") BZ[s, b] = v
    }
}
END {
    for (s in S) {
        print "C\037" out("pg_probackup", "config", NAME[s], "", "local", cat, "", "", 0, "", "", "", "", "", "ok", ver)
        for (b = 0; b < NB[s]; b++) {
            sk = BE[s, b]; sub(/^U:/, "", sk)
            printf "B\037%s\037%s\037", NAME[s], sk
            print out("pg_probackup", "backup", NAME[s], "", "local", "", "", "", "", BT[s, b], BS[s, b], BE[s, b],
                BZ[s, b], "", BX[s, b], ver)
        }
    }
}
'

probackup_rows() {
    PPB=$(command -v pg_probackup 2>/dev/null)
    if [ -z "$PPB" ]; then
        for v in 18 17 16 15 14 13 12 11 10; do
            PPB=$(command -v "pg_probackup-$v" 2>/dev/null) && [ -n "$PPB" ] && break
        done
    fi
    [ -n "$PPB" ] || return 0
    ver=$("$PPB" --version 2>/dev/null | awk '{ print $2; exit }')
    probackup_catalogs | while IFS= read -r cat; do
        [ -d "$R$cat" ] || continue
        # $PPB — pg_probackup или pg_probackup-NN из PATH; только show (список бэкапов каталога)
        out=$(t60 "$PPB" show --format=json -B "$cat" 2>/dev/null)
        rc=$?
        if [ $rc -ne 0 ]; then
            row 'pg_probackup' error '' '' local "$cat" '' '' "$rc" '' '' '' '' '' error "$ver"
            continue
        fi
        printf '%s\n' "$out" | awk "$JSON_FLAT" | awk -v ver="$ver" -v cat="$cat" "$TIME_U$PROB_ROWS"
    done
}

# barman_rows — Barman: бэкапы на сервере Barman или в облаке, отсюда не видны; строка — что он есть
barman_rows() {
    if command -v barman-wal-archive >/dev/null 2>&1 || command -v barman-cloud-backup-list >/dev/null 2>&1 || \
       command -v barman >/dev/null 2>&1; then
        row 'barman' config '' '' '' '' '' '' '' '' '' '' '' '' external ''
    fi
}

check() {
    rows=$({ pgbackrest_rows; walg_rows; probackup_rows; barman_rows; } 2>/dev/null < /dev/null)
    [ -n "$rows" ] || return 0
    {
        printf '%s\n' "$rows" | awk -F"$US" '$1 == "C"' | cut -d"$US" -f 2-
        printf '%s\n' "$rows" | awk -F"$US" '$1 == "B"' | sort -t"$US" -k 2,2 -k 3,3r | \
            awk -F"$US" '++n[$2] <= 50' | cut -d"$US" -f 4-
    } | while IFS="$US" read -r tool kind stanza repo rtype rdir ret cipher code btype st fi size stored status ver; do
        se=$(to_epoch "$st")
        fe=$(to_epoch "$fi")
        age=''
        [ -n "$fe" ] && age=$((NOW - fe))
        emit "$tool" "$kind" "$stanza" "$repo" "$rtype" "$rdir" "$ret" "$cipher" "$code" "$btype" "$(iso "$se")" \
            "$(iso "$fe")" "$age" "$size" "$stored" "$status" "$ver"
    done
    return 0
}
