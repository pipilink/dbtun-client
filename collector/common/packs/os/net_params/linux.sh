# os.sec.net_params: параметры listener.ora и sqlnet.ora по записям; адреса listener — в os.sec.listener_addresses

NET_CLASSIFY='
function out(l, p, v) { row(f(file) f(l) f(p) f(substr(v, 1, 512))) }
{
    key = $1; val = $2
    if (file == "sqlnet.ora") {
        if (key ~ /^(SQLNET|TCP|NAMES|IPC|TNSPING|SDP)\./ ||
            key ~ /^(SSL|TRACE|LOG|SEC|NAMESCTX|LDAP|OKV|EXADIRECT|NNE|RADIUS|TOKEN|AZURE|OCI|HTTPS|CLIENT|ACCEPT|WALLET|ENCRYPTION)_/ ||
            key ~ /^(ADR_BASE|DIAG_ADR_ENABLED|DISABLE_OOB|BEQUEATH_DETACH|USE_DEDICATED_SERVER|DEFAULT_SDU_SIZE|RECV_BUF_SIZE|SEND_BUF_SIZE|USE_CMAN|AUTOMATIC_IPC|IFILE)$/)
            out("", key, val)
        else
            out("", "?", "")
        next
    }
    if (key ~ /^SID_LIST_/) {
        l = substr(key, 10)
        split("", g)
        n = groups(val, "SID_DESC", g)
        for (i = 1; i <= n; i++) {
            prog = kv(g[i], "PROGRAM")
            sub(/.*\//, "", prog)
            out(l, "SID_DESC", tolower(prog))
            gu = toupper(g[i])
            if ((p = index(gu, "EXTPROC_DLLS=")) > 0) {
                t = substr(gu, p + 13)
                out(l, "SID_DESC.EXTPROC_DLLS", (t ~ /^ANY/) ? "ANY" : ((t ~ /^ONLY/) ? "ONLY" : "LIST"))
            }
        }
        next
    }
    best = lparam(key)
    if (best != "") {
        out((key == best) ? "" : substr(key, length(best) + 2), best, val)
        next
    }
    if (toupper(val) ~ /\((DESCRIPTION|ADDRESS)/) next
    if (key ~ /^(SSL_VERSION|SSL_CIPHER_SUITES|SSL_CERT_REVOCATION|IFILE)$/) { out("", key, val); next }
    out(key, "?", "")
}
'

check() {
    tns_dir
    [ -n "$TNS_DIR" ] || { echo "ORACLE_HOME and TNS_ADMIN are not set" >&2; return 6; }
    for nf in listener.ora sqlnet.ora; do
        [ -r "$R$TNS_DIR/$nf" ] || continue
        awk "$NET_PARSE" "$R$TNS_DIR/$nf" | awk -F"$US" -v file="$nf" "$AWK_LIB$NET_LIB$NET_CLASSIFY"
    done
    return 0
}
