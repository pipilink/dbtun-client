# os.rel.dir_usage: число, объём и возраст файлов журналов и дампов. GNU find -printf, а без find (минимальные
# образы) — ls -lA --time-style=+%s (GNU coreutils). Имена фильтрует awk по регулярному выражению.

# AGG: строки "время размер имя" -> "файлов<TAB>байт<TAB>старейший<TAB>новейший" по файлам, чьё имя подходит под re
AGG='{ name = $3; for (i = 4; i <= NF; i++) name = name " " $i
       if (re != "" && name !~ re) next
       t = int($1); n++; s += $2; if (!mn || t < mn) mn = t; if (t > mx) mx = t }
END { if (n) printf "%d\t%.0f\t%d\t%d", n, s, mn, mx }'

# LS: вывод ls -lA[R] --time-style=+%s -> "время размер имя" для обычных файлов
LS='$1 ~ /^-/ && NF >= 7 { name = $7; for (i = 8; i <= NF; i++) name = name " " $i; print $6, $5, name }'

# usage ROLE DIR DEPTH REGEX — строка, если в каталоге есть такие файлы (DEPTH 1 — только сам каталог)
usage() {
    role=$1; d=$2; depth=$3; re=$4
    [ -d "$R$d" ] || return 0
    if command -v find >/dev/null 2>&1; then
        a=$(find "$R$d" -maxdepth "$depth" -type f -printf '%T@ %s %f\n' 2>/dev/null | awk -v re="$re" "$AGG")
    elif [ "$depth" -gt 1 ]; then
        a=$(ls -lAR --time-style=+%s "$R$d" 2>/dev/null | awk "$LS" | awk -v re="$re" "$AGG")
    else
        a=$(ls -lA --time-style=+%s "$R$d" 2>/dev/null | awk "$LS" | awk -v re="$re" "$AGG")
    fi
    [ -n "$a" ] || return 0
    mn=$(printf '%s' "$a" | cut -f 3)
    mx=$(printf '%s' "$a" | cut -f 4)
    emit "$role" "$d" "$(printf '%s' "$a" | cut -f 1)" "$(printf '%s' "$a" | cut -f 2)" \
        "$(date -d "@$mn" '+%Y-%m-%dT%H:%M:%S' 2>/dev/null)" "$(date -d "@$mx" '+%Y-%m-%dT%H:%M:%S' 2>/dev/null)"
}

check() {
    if [ "$DBMS" = postgres ]; then
        for d in $(db_dirs pglog); do usage pglog "$d" 1 ''; done
        h='[0-9A-F]'
        h8="$h$h$h$h$h$h$h$h"                         # без {24}: старый mawk интервалов в регулярных выражениях не знает
        for d in $(db_dirs archive); do usage archive "$d" 1 "^$h8$h8$h8([.].*)?\$"; done
        return 0
    fi
    for d in $(db_dirs audit); do usage audit "$d" 1 '[.](aud|xml)$'; done
    for d in $(db_dirs trace); do usage trace "$d" 1 '[.](trc|trm)$'; done
    for d in $(db_dirs incident); do usage incident "$d" 4 ''; done
    for d in $(db_dirs cdump); do usage cdump "$d" 3 ''; done
    for d in $(db_dirs dump); do usage dump "$d" 1 '[.]dmp$'; done
    for base in $(db_dirs adr diag); do
        for ld in "$R$base"/diag/tnslsnr/*/*/trace "$R$base"/diag/tnslsnr/*/*/alert; do
            [ -d "$ld" ] || continue
            usage listener_log "${ld#"$R"}" 1 '([.]log|^log.*[.]xml)$'
        done
    done
    return 0
}
