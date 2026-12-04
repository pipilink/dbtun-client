# os.sec.net_files: listener.ora, sqlnet.ora, tnsnames.ora в действующем каталоге Oracle Net

check() {
    tns_dir
    [ -n "$TNS_DIR" ] || { echo "ORACLE_HOME and TNS_ADMIN are not set" >&2; return 6; }
    for nf in listener.ora sqlnet.ora tnsnames.ora; do
        p="$R$TNS_DIR/$nf"
        if [ -e "$p" ]; then
            link=false
            [ -L "$p" ] && link=true
            emit "$nf" "$TNS_DIR" "$TNS_SRC" true "$link" "$(stat -L -c %a "$p" 2>/dev/null)" \
                "$(stat -L -c %U "$p" 2>/dev/null)" "$(stat -L -c %s "$p" 2>/dev/null)" "$(mtime_iso "$p")"
        else
            emit "$nf" "$TNS_DIR" "$TNS_SRC" false "" "" "" "" ""
        fi
    done
    return 0
}
