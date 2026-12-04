# os.rel.fs_usage: df по каталогам файлов базы ($DBTUN_PATHS), ORACLE_HOME и (PostgreSQL) локальным хранилищам бэкапов

check() {
    if [ "$DBMS" = postgres ]; then
        roles='pgdata pgwal tablespace pglog archive backup'
    else
        roles='datafile tempfile redo control archive fra diag trace audit dump home'
    fi
    for role in $roles; do
        if [ "$role" = home ]; then
            dirs=${ORACLE_HOME:-}
            dirs=${dirs%/}
        elif [ "$role" = backup ]; then
            dirs=$(backup_dirs | cut -f 2 | awk '!seen[$0]++')
        else
            dirs=$(db_dirs "$role")
        fi
        [ -n "$dirs" ] || continue
        printf '%s\n' "$dirs" | while IFS= read -r d; do
            if [ ! -d "$R$d" ]; then
                emit "$role" "$d" false "" "" "" "" "" "" "" ""
                continue
            fi
            sp=$(df -Pk "$R$d" 2>/dev/null | awk 'NR == 2 { m = $6; for (i = 7; i <= NF; i++) m = m " " $i
                printf "%.0f\t%.0f\t%.0f\t%s", $2 * 1024, $3 * 1024, $4 * 1024, m }')
            ino=$(df -Pi "$R$d" 2>/dev/null | awk 'NR == 2 && $2 > 0 { printf "%s\t%s", $2, $3 }')
            size=$(printf '%s' "$sp" | cut -f 1)
            used=$(printf '%s' "$sp" | cut -f 2)
            avail=$(printf '%s' "$sp" | cut -f 3)
            mnt=$(printf '%s' "$sp" | cut -f 4)
            emit "$role" "$d" true "$mnt" "$(stat -f -c %T "$R$d" 2>/dev/null | cut -c 1-16)" \
                "$(stat -c %d "$R$d" 2>/dev/null)" "$size" "$used" "$avail" \
                "$(printf '%s' "$ino" | cut -f 1)" "$(printf '%s' "$ino" | cut -f 2)"
        done
    done
    return 0
}
