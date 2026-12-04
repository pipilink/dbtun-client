# os.sec.listener_addresses: (ADDRESS = …) в описаниях listener из listener.ora

LSNR_ADDR='
{
    key = $1; val = $2
    if (key ~ /^SID_LIST_/ || lparam(key) != "") next
    split("", g)
    n = groups(val, "ADDRESS", g)
    for (i = 1; i <= n; i++) {
        proto = toupper(kv(g[i], "PROTOCOL"))
        host = kv(g[i], "HOST")
        port = kv(g[i], "PORT")
        if (port !~ /^[0-9]+$/) port = ""
        row(f(key) f(proto) f(host) f(port) f(scope(host)))
    }
}
'

check() {
    tns_dir
    [ -n "$TNS_DIR" ] || { echo "ORACLE_HOME and TNS_ADMIN are not set" >&2; return 6; }
    [ -r "$R$TNS_DIR/listener.ora" ] || return 0
    awk "$NET_PARSE" "$R$TNS_DIR/listener.ora" | awk -F"$US" "$AWK_LIB$NET_LIB$LSNR_ADDR"
    return 0
}
