# dbtun-collector: вывод обёрнутого варианта -> JSON Lines.
# Вход: строки "R<US>v1<US>v2...<US>", маркер "#dbtun-end", прочее (ошибки, шум) игнорируется.
# Завершающий <US> защищает пробелы в конце последнего поля от trimspool; строки без него (до 0.1.5) тоже принимаются.
# Параметры: -v cols="name:type,..." -v maxrows=N -v statf=файл_со_счётчиками
# Значения уже экранированы в SQL: \\ \n \r \t; NULL = \N. Здесь: кавычки, прочие управляющие символы, типы.
# Портабельно для gawk, mawk и BWK awk: без интервалов {n} в регулярках.

BEGIN {
    FS = "\037"
    n = split(cols, c, ",")
    for (i = 1; i <= n; i++) {
        split(c[i], p, ":")
        name[i] = p[1]
        type[i] = p[2]
    }
    ctl = ""
    for (i = 1; i < 32; i++) {
        if (i == 9 || i == 10 || i == 13 || i == 31) continue
        ch = sprintf("%c", i)
        ctl = ctl ch
        esc[ch] = sprintf("\\u%04x", i)
    }
    ctlre = "[" ctl "]"
    rows = 0; bad = 0; endseen = 0; trunc = 0
    maxrows = maxrows + 0
}

$0 == "#dbtun-end" { endseen = 1; next }

substr($0, 1, 2) != ("R" "\037") { next }

{
    nf = NF
    if (nf == n + 2 && $nf == "") nf = n + 1
    if (nf != n + 1) { bad++; next }
    if (maxrows > 0 && rows >= maxrows) { trunc = 1; next }
    badrow = 0
    out = "{"
    for (i = 1; i <= n; i++)
        out = out (i > 1 ? "," : "") "\"" name[i] "\":" fmt($(i + 1), type[i])
    if (badrow) { bad++; next }
    print out "}"
    rows++
}

END {
    printf "rows=%d\ntruncated=%d\nendseen=%d\nbad=%d\n", rows, trunc, endseen, bad > statf
}

function fmt(v, t,    k, s, r) {
    if (v == "\\N") return "null"
    if (t == "string" || t == "bool") {
        gsub(/"/, "\\\"", v)
        if (v ~ ctlre) {
            r = ""
            for (k = 1; k <= length(v); k++) {
                s = substr(v, k, 1)
                r = r ((s in esc) ? esc[s] : s)
            }
            v = r
        }
        return "\"" v "\""
    }
    if (t == "time") {
        if (v !~ /^[0-9][0-9][0-9][0-9]-[01][0-9]-[0-3][0-9]T[0-2][0-9]:[0-5][0-9]:[0-6][0-9]$/) { badrow = 1; return "null" }
        return "\"" v "\""
    }
    if (t == "int") {
        if (v !~ /^-?[0-9]+$/) { badrow = 1; return "null" }
        return v
    }
    if (t == "number") {
        if (v == "Nan" || v == "NaN" || v ~ /^-?Inf/) return "null"
        sub(/^\./, "0.", v)
        sub(/^-\./, "-0.", v)
        if (v !~ /^-?[0-9]+(\.[0-9]+)?([eE][-+]?[0-9]+)?$/) { badrow = 1; return "null" }
        return v
    }
    badrow = 1
    return "null"
}
