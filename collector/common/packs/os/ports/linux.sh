# os.sec.ports: сокеты TCP в состоянии LISTEN (/proc/net/tcp, /proc/net/tcp6), владелец по /etc/passwd

PORTS='
function hex(s,   i, n) {
    n = 0
    s = toupper(s)
    for (i = 1; i <= length(s); i++) n = n * 16 + index("0123456789ABCDEF", substr(s, i, 1)) - 1
    return n
}
function ip4(h) { return hex(substr(h, 7, 2)) "." hex(substr(h, 5, 2)) "." hex(substr(h, 3, 2)) "." hex(substr(h, 1, 2)) }
function ip6(h,   i, j, w, b, z, o, g) {
    for (i = 0; i < 4; i++) {
        w = substr(h, i * 8 + 1, 8)
        for (j = 0; j < 4; j++) b[i * 4 + j] = toupper(substr(w, 7 - 2 * j, 2))
    }
    z = 0
    for (j = 0; j < 16; j++) if (b[j] == "00") z++; else break
    if (z == 16) return "::"
    if (z == 15 && b[15] == "01") return "::1"
    if (z == 10 && b[10] b[11] == "FFFF") return "::ffff:" hex(b[12]) "." hex(b[13]) "." hex(b[14]) "." hex(b[15])
    o = ""
    for (j = 0; j < 8; j++) {
        g = tolower(b[2 * j] b[2 * j + 1])
        sub(/^0+/, "", g)
        if (g == "") g = "0"
        o = o (j ? ":" : "") g
    }
    return o
}
BEGIN {
    n = split(ssmap, m, ";")
    for (i = 1; i <= n; i++) { k = index(m[i], "="); if (k) P[substr(m[i], 1, k - 1)] = substr(m[i], k + 1) }
}
FILENAME == pw { split($0, a, ":"); if (a[3] != "") U[a[3]] = a[1]; next }
FNR > 1 && $4 == "0A" {
    split($2, la, ":")
    six = (FILENAME ~ /tcp6$/)
    addr = six ? ip6(la[1]) : ip4(la[1])
    port = hex(la[2])
    k = six "|" addr "|" port
    if (k in seen) next
    seen[k] = 1
    sc = (addr ~ /^::ffff:/) ? scope(substr(addr, 8)) : scope(addr)
    own = ($8 in U) ? U[$8] : $8
    row(f(six ? "tcp6" : "tcp") f(addr) f(port) f(sc) f(own) f(P[port]))
}
'

check() {
    files=''
    for t in tcp tcp6; do
        [ -r "$R/proc/net/$t" ] && files="$files $R/proc/net/$t"
    done
    [ -n "$files" ] || { echo "cannot read /proc/net/tcp" >&2; return 5; }
    ssmap=''
    if [ -z "$R" ] && command -v ss >/dev/null 2>&1; then
        ssmap=$(ss -ltnp 2>/dev/null | awk 'NR > 1 { n = split($4, a, ":")
            if (match($0, /users:\(\("[^"]*"/)) printf "%s=%s;", a[n], substr($0, RSTART + 9, RLENGTH - 10) }')
    fi
    pw="$R/etc/passwd"
    [ -r "$pw" ] || pw=/dev/null
    # shellcheck disable=SC2086
    awk -v pw="$pw" -v ssmap="$ssmap" "$AWK_LIB$PORTS" "$pw" $files
    return 0
}
