# os.rel.backup_agents: агенты систем резервного копирования — каталог установки, процесс службы, библиотека SBT.
# Конфигурация агентов (серверы бэкапа, политики, клиенты) не читается.

# AGENTS: продукт|признаки установки (каталог или файл)|процессы службы (comm, до 15 знаков; пусто — постоянной службы
# нет)|библиотеки SBT модуля Oracle (допустим шаблон)|файл версии. Пути — по документации производителей.
AGENTS='netbackup|/usr/openv/netbackup|bpcd vnetd pbx_exchange|/usr/openv/netbackup/bin/libobk.so64 /usr/openv/netbackup/bin/libobk.so64.1 /usr/openv/netbackup/bin/libobk.so|/usr/openv/netbackup/bin/version
commvault|/opt/commvault /etc/CommVaultRegistry|cvd cvlaunchd cvfwd|/opt/commvault/Base/libobk.so /opt/commvault/Base64/libobk.so|
tsm|/opt/tivoli/tsm/client|dsmcad dsmc|/opt/tivoli/tsm/client/oracle/bin64/libobk.so /opt/tivoli/tsm/client/oracle/bin/libobk.so|
dataprotector|/opt/omni /etc/opt/omni|inet|/opt/omni/lib/libob2oracle8_64bit.so /opt/omni/lib/libob2oracle8.so|
networker|/nsr /usr/sbin/nsrexecd|nsrexecd|/usr/lib/libnsrora.so /usr/lib64/libnsrora.so|
veeam|/etc/veeam /usr/bin/veeamconfig|veeamservice||
veeam_rman|/opt/veeam/VeeamPluginforOracleRMAN||/opt/veeam/VeeamPluginforOracleRMAN/libOracleRMANPlugin.so|
avamar|/usr/local/avamar|avagent avagent.bin|/usr/local/avamar/lib/libobk_avamar64.so /usr/local/avamar/lib/libobk_avamar.so|
bacula|/etc/bacula /opt/bacula|bacula-fd||
bareos|/etc/bareos|bareos-fd||
rubackup|/opt/rubackup|rubackup_client|/opt/rubackup/modules/*oracle*|
cyberbackup|/usr/lib/cyberprotect /usr/lib/Cyberprotect /opt/cyberprotect /etc/cyberprotect|||
acronis|/usr/lib/Acronis /etc/Acronis|||
osb|/usr/local/oracle/backup /etc/obconfig|observiced|/usr/local/oracle/backup/lib/libobk.so|'

# procs — имена процессов (/proc/<pid>/comm) по одному в строке; код 1 — процессы других пользователей не видны
procs() {
    [ -r "$R/proc/1/comm" ] || return 1
    cat "$R"/proc/[0-9]*/comm 2>/dev/null | sort -u
    return 0
}

check() {
    pvis=1
    plist=$(procs) || pvis=0
    printf '%s\n' "$AGENTS" | while IFS='|' read -r prod marks pnames libs verf; do
        [ -n "$prod" ] || continue
        found=''
        for m in $marks; do
            [ -e "$R$m" ] && { found=1; break; }
        done
        [ -n "$found" ] || continue
        run=''
        if [ $pvis = 1 ] && [ -n "$pnames" ]; then
            run=false
            for p in $pnames; do
                printf '%s\n' "$plist" | grep -qx "$p" && { run=true; break; }
            done
        fi
        mod=false
        for l in $libs; do
            for f in "$R"$l; do
                [ -e "$f" ] && { mod=true; break 2; }
            done
        done
        ver=''
        if [ -n "$verf" ] && [ -r "$R$verf" ]; then
            ver=$(awk '{ for (i = NF; i > 0; i--) if ($i ~ /^[0-9]+(\.[0-9]+)+$/) { print $i; exit } }' "$R$verf")
        fi
        emit "$prod" "$run" "$mod" "$ver"
    done
    # библиотека SBT по умолчанию: RMAN без SBT_LIBRARY берёт $ORACLE_HOME/lib/libobk.so — ссылку на библиотеку
    # производителя
    if [ -n "${ORACLE_HOME:-}" ] && [ -e "$R${ORACLE_HOME%/}/lib/libobk.so" ]; then
        emit sbt_libobk '' true ''
    fi
    return 0
}
