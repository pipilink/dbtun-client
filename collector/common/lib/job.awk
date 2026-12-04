# job.awk — разбор задания сервиса (dbtun-job/1, docs/spec/check-pack-format.md §6) без jq и python.
# Раскладывает JSON в строки «путь<TAB>значение»: ключи объекта — через точку, элементы массива — номером с нуля
# (checks.0.params.sql_ids.3). null — \N. Строки: экранирование только \" \\ \/; \uXXXX, управляющие символы и
# табуляция в строке — ошибка (в задании их не бывает). Ключи — только [a-z0-9_]. Ошибка — строка «!error<TAB>текст»
# и код 2; что значения допустимы, проверяет collect.sh по шаблонам параметров.
# POSIX awk: mawk, gawk, BusyBox, BSD awk.

function fail(m) {
    print "!error\t" m
    failed = 1
    exit 2
}

function ws() {
    while (pos <= n && index(" \t\r\n", substr(doc, pos, 1)) > 0) pos++
}

function str(    c, e, s) {
    if (substr(doc, pos, 1) != "\"") fail("a string is expected at character " pos)
    pos++
    s = ""
    while (1) {
        if (pos > n) fail("unterminated string")
        c = substr(doc, pos, 1)
        if (c == "\"") { pos++; return s }
        if (c == "\\") {
            e = substr(doc, pos + 1, 1)
            if (e == "\"" || e == "\\" || e == "/") s = s e
            else fail("escape \\" e " is not supported in a job")
            pos += 2
            continue
        }
        if (index(ctl, c) > 0) fail("control character in a string at character " pos)
        s = s c
        pos++
    }
}

function num(    start) {
    start = pos
    if (substr(doc, pos, 1) == "-") pos++
    while (pos <= n && index("0123456789.eE+-", substr(doc, pos, 1)) > 0) pos++
    if (pos == start) fail("a number is expected at character " pos)
    return substr(doc, start, pos - start)
}

function emit(path, v) {
    if (path == "") fail("a value outside an object")
    print path "\t" v
    items++
    if (items > 2000) fail("too many values in the job")
}

function val(path, depth,    c) {
    if (depth > 8) fail("the job is nested too deep")
    ws()
    c = substr(doc, pos, 1)
    if (c == "{") { obj(path, depth); return }
    if (c == "[") { arr(path, depth); return }
    if (c == "\"") { emit(path, str()); return }
    if (substr(doc, pos, 4) == "null") { pos += 4; emit(path, "\\N"); return }
    if (substr(doc, pos, 4) == "true") { pos += 4; emit(path, "true"); return }
    if (substr(doc, pos, 5) == "false") { pos += 5; emit(path, "false"); return }
    if (index("-0123456789", c) > 0) { emit(path, num()); return }
    fail("unexpected character at " pos)
}

function obj(path, depth,    k, c) {
    pos++
    ws()
    if (substr(doc, pos, 1) == "}") { pos++; return }
    while (1) {
        ws()
        k = str()
        if (k !~ /^[a-z0-9_]+$/) fail("bad key \"" k "\"")
        ws()
        if (substr(doc, pos, 1) != ":") fail("':' is expected at character " pos)
        pos++
        val(path == "" ? k : path "." k, depth + 1)
        ws()
        c = substr(doc, pos, 1)
        pos++
        if (c == ",") continue
        if (c == "}") return
        fail("',' or '}' is expected at character " (pos - 1))
    }
}

function arr(path, depth,    i, c) {
    pos++
    ws()
    if (substr(doc, pos, 1) == "]") { pos++; return }
    i = 0
    while (1) {
        val(path "." i, depth + 1)
        i++
        ws()
        c = substr(doc, pos, 1)
        pos++
        if (c == ",") continue
        if (c == "]") return
        fail("',' or ']' is expected at character " (pos - 1))
    }
}

BEGIN {
    for (i = 1; i < 32; i++) ctl = ctl sprintf("%c", i)
}

{ doc = doc $0 "\n" }

END {
    if (failed) exit 2
    n = length(doc)
    pos = 1
    ws()
    if (substr(doc, pos, 1) != "{") fail("the job must be a JSON object")
    val("", 0)
    ws()
    if (pos <= n) fail("extra text after the job at character " pos)
}
