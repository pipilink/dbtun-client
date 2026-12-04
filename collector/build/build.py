#!/usr/bin/env python3
"""Сборка выпуска коллектора (docs/spec/check-pack-format.md §4).

Шаги: статический анализатор check.yaml, SQL и shell -> обёртка вариантов -> index.tsv и schemas.json -> tar.gz + SHA256SUMS.
Пакеты СУБД — collector/<dbms>/packs, общие пакеты (os — проверки ОС) — collector/common/packs.
Работает только в CI и у разработчика; на сервер клиента попадает собранный выпуск.

    python3 collector/build/build.py [--dbms oracle|postgres] [--out collector/dist]
"""
import argparse
import gzip
import hashlib
import json
import re
import shutil
import sys
import tarfile
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[1]          # collector/
TYPES = {"string", "int", "number", "bool", "time"}
PLAIN_CLASSES = {"metric", "time", "enum", "id.sql", "id.plan", "path", "ip", "sql_text", "plan_text",
                 "param_value", "net_value", "free_text"}
IDENT_KINDS = {"db", "dbid", "instance", "host", "service", "schema", "user", "role", "osuser", "table", "index",
               "column", "object", "tablespace", "module", "program"}
UNITS = {"us", "ms", "s", "bytes", "blocks", "count", "pct"}
REQUIRES = {"diag_pack", "tuning_pack", "statspack", "sample", "sysdba", "superuser", "monitor", "awr_pdb"}
RE_EXT_REQ = re.compile(r"^ext:[a-z0-9_]+$")     # PostgreSQL: расширение создано в базе подключения и загружено
EDITIONS = {"EE", "SE", "SE2", "XE", "FREE", "PE"}
BUILTIN_PARAMS = {"dbid", "begin_snap", "end_snap", "window_days", "since", "sample_begin", "snap", "sample_id",
                  "sample_secs"}
SAMPLE_VARIANT = "sample"      # строки даёт выборка коллектора (collector/oracle/sample), а не свой SQL
DBMS_PREFIX = {"oracle": "ora", "postgres": "pg"}
OS_GROUPS = ("inv", "perf", "rel", "sec")     # id проверки ОС: os.<группа>.<имя>
OS_KINDS = {"linux"}
MAX_ROW_CHARS = 1500
# Пакет ОС (collector/common/packs) пока про сервер Oracle: listener, ora_pmon, каталоги файлов из v$.
COMMON_PACKS_DBMS = {"oracle", "postgres"}
# Реестр схем dbtun-prep (agent/internal/registry): выпуски, которые dbtun-prep умеет готовить (PostgreSQL — с 0.1.14).
REGISTRY_DBMS = {"oracle", "postgres"}
# Проверка уровня базы PostgreSQL (scope: database) выполняется в каждой базе кластера; колонку базы добавляет сборщик.
DATNAME = {"name": "datname", "type": "string", "class": "ident.db", "max_len": 63}

# время файлов в архиве выпуска — постоянное (01.01.2026 00:00 UTC): архив зависит только от содержимого
ARCHIVE_MTIME = 1767225600

FORBIDDEN_WORDS = ["insert", "update", "delete", "merge", "create", "alter", "drop", "truncate", "grant", "revoke",
                   "rename", "begin", "declare", "exec", "execute", "call", "commit", "rollback", "savepoint", "lock"]
RE_FORBIDDEN = re.compile(r"\b(" + "|".join(FORBIDDEN_WORDS) + r")\b", re.I)
RE_FOR_UPDATE = re.compile(r"\bfor\s+update\b", re.I)
RE_DIAG = re.compile(r"\b(g?v\$active_session_history|dba_hist_\w+|awr_(?:root|pdb|cdb)_\w+|dbms_workload_repository)\b",
                     re.I)
RE_TUNING = re.compile(r"\b(g?v\$sql_monitor|g?v\$sql_plan_monitor|dba_sqltune_\w+|dba_sql_profiles)\b", re.I)
RE_ADVISOR = re.compile(r"\bdba_advisor_\w+\b", re.I)
RE_STATSPACK = re.compile(r"\bstats\$\w+", re.I)
RE_OBJECTS = re.compile(r"\b((?:g?v|x)\$\w+|dba_\w+|cdb_\w+|awr_(?:root|pdb|cdb)_\w+|stats\$\w+|sys\.[\w$#]+|"
                        r"(?:dbms|utl)_\w+(?:\.\w+)?)", re.I)
RE_SECRET = re.compile(r"\b(password|spare4|rolpassword|passwd)\b", re.I)
RE_PARAM = re.compile(r"&&dbtun_(\w+)")
RE_VERSION = re.compile(r"(>=|<)\s*(\d+)\.(\d+)")
RE_COLNAME = re.compile(r"^[a-z][a-z0-9_]*$")
# Параметр задания (§6): список значений, каждое — по шаблону. Шаблон проверяет collect.sh через grep -E: только
# якоря, классы символов и повторы — без групп, альтернатив и экранирования (их по-разному понимают grep старых систем).
# В классах символов — ещё «_» и «.» (имена PostgreSQL «схема.таблица.колонка»); «.» вне класса — любой знак, нельзя.
RE_PARAM_PATTERN = re.compile(r"^\^[][0-9a-zA-Z{},._-]+\$$")
MAX_PARAM_ITEMS = 200


class BuildError(Exception):
    pass


# --- Статический анализатор вариантов ОС (shell): только чтение -------------------------------------------------
# Вне строк в одинарных кавычках (там — программы awk) запрещены команды записи, процессов, сети и СУБД; вывод — только
# в stdout: «>» допустим лишь как >/dev/null, 2>&1, >&2. В программах awk — без system(), конвейеров и вывода в файл.
SH_FORBIDDEN = ["rm", "rmdir", "mv", "cp", "dd", "ln", "chmod", "chown", "chgrp", "chattr", "touch", "truncate", "tee",
                "mkdir", "mkfifo", "mknod", "kill", "pkill", "killall", "sudo", "su", "doas", "mount", "umount",
                "sysctl", "systemctl", "service", "shutdown", "reboot", "halt", "poweroff", "useradd", "userdel",
                "usermod", "groupadd", "passwd", "chpasswd", "mkfs", "fdisk", "parted", "lvcreate", "lvremove", "curl",
                "wget", "nc", "ncat", "netcat", "telnet", "ssh", "scp", "sftp", "ftp", "rsync", "perl", "python",
                "python2", "python3", "ruby", "php", "node", "eval", "exec", "source", "sqlplus", "rman", "lsnrctl",
                "srvctl", "crsctl", "asmcmd", "dbca", "netca", "opatch", "xargs", "nohup", "setsid", "nice", "renice",
                "ionice", "iptables", "firewall-cmd", "ip", "ifconfig", "tar", "gzip", "gunzip", "zip", "unzip",
                "split", "shred", "install", "patch", "crontab", "trap",
                # PostgreSQL: клиенты и утилиты сервера, инструменты бэкапа (их «только чтение» — в SH_ALLOWED ниже)
                "psql", "pg_ctl", "pg_dump", "pg_dumpall", "pg_restore", "pg_basebackup", "pg_rewind", "pg_resetwal",
                "pg_archivecleanup", "pg_receivewal", "pg_checksums", "pgbackrest", "wal-g", "pg_probackup", "barman",
                "envdir"]
RE_SH_FORBIDDEN = re.compile(r"(?<![\w./$*=-])(" + "|".join(map(re.escape, SH_FORBIDDEN)) + r")(?![\w./*-])")
RE_SH_FIND_WRITE = re.compile(r"\s-(exec|execdir|ok|okdir|delete|fprint0?|fprintf|fls)\b")
RE_SH_SED_INPLACE = re.compile(r"\bsed\b[^|;\n]*\s-[a-zA-Z]*i")
RE_SH_REDIRECT = re.compile(r"(>>?)(&[12]|\s*/dev/null)?")
RE_AWK_SYSTEM = re.compile(r"\bsystem\s*\(|\|\s*getline|\|&|\bprintf?\b[^;\n{}]*[^=!<>]>[^=]")
# разрешённые формы запрещённых слов: только чтение. Инструменты бэкапа PostgreSQL — только команды списка бэкапов
# (pgbackrest info без записи журнала в файл, wal-g backup-list, pg_probackup show), только из lib/os.sh
SH_ALLOWED_CRONTAB = re.compile(
    r"crontab -l\b|command -v crontab\b"
    r"|command -v (?:pgbackrest|wal-g|envdir|pg_probackup|barman-cloud-backup-list|barman|barman-wal-archive)\b"
    r"|pgbackrest --output=json --log-level-file=off --log-level-console=off --log-level-stderr=error info\b"
    r"|pgbackrest version\b|wal-g --version\b"
    r"|(?:envdir \"\$[A-Za-z_]+\" )?wal-g backup-list --json --detail\b"
    r"|pg_probackup show --format=json\b")


def sh_split(text):
    """Код shell без комментариев: строки в одинарных кавычках (программы awk) заменены на '' и собраны отдельно.
    Учитываются двойные кавычки и $( … ) внутри них. None — кавычки не сбалансированы."""
    plain, quoted = [], []
    stack, depth = ["code"], [0]
    i, n = 0, len(text)
    while i < n:
        c = text[i]
        if c == "\\":
            plain.append(text[i:i + 2])
            i += 2
            continue
        if stack[-1] == "code":
            if c == "'":
                j = text.find("'", i + 1)
                if j < 0:
                    return None
                quoted.append(text[i + 1:j])
                plain.append("''")
                i = j + 1
                continue
            if c == '"':
                stack.append("dq")
                depth.append(0)
            elif c == "#" and (i == 0 or text[i - 1] in " \t\n;|&("):
                j = text.find("\n", i)
                i = n if j < 0 else j
                continue
            elif c == "(":
                depth[-1] += 1
            elif c == ")":
                if depth[-1] == 0 and len(stack) > 1:
                    stack.pop()
                    depth.pop()
                else:
                    depth[-1] -= 1
            plain.append(c)
            i += 1
            continue
        if c == '"':
            stack.pop()
            depth.pop()
        elif text.startswith("$(", i):
            stack.append("code")
            depth.append(0)
            plain.append("$(")
            i += 2
            continue
        plain.append(c)
        i += 1
    if len(stack) != 1:
        return None
    return "".join(plain), quoted


def lint_sh(text, where):
    split = sh_split(text)
    if split is None:
        raise BuildError(f"{where}:\n  - unbalanced quotes")
    plain, quoted = split
    errors = []
    m = RE_SH_FORBIDDEN.search(SH_ALLOWED_CRONTAB.sub("", plain))
    if m:
        errors.append(f"forbidden command '{m.group(1)}' (read-only: no writes, processes, network or database)")
    m = RE_SH_FIND_WRITE.search(plain)
    if m:
        errors.append(f"find -{m.group(1)} is not allowed")
    if RE_SH_SED_INPLACE.search(plain):
        errors.append("sed -i is not allowed")
    for m in RE_SH_REDIRECT.finditer(plain):
        if m.group(1) == ">>" or not m.group(2):
            errors.append("redirection to a file is not allowed: output goes only to stdout (>/dev/null, 2>&1, >&2)")
            break
    for q in quoted:
        m = RE_AWK_SYSTEM.search(q)
        if m:
            errors.append(f"awk: '{m.group(0).strip()}' is not allowed (no commands, pipes or file output)")
            break
    if errors:
        raise BuildError(f"{where}:\n  - " + "\n  - ".join(errors))


def strip_sql(text):
    """Текст без комментариев и строковых литералов — для поиска запрещённых слов."""
    out, i, n = [], 0, len(text)
    while i < n:
        if text.startswith("--", i):
            j = text.find("\n", i)
            i = n if j < 0 else j
        elif text.startswith("/*", i):
            j = text.find("*/", i + 2)
            i = n if j < 0 else j + 2
            out.append(" ")
        elif text[i] == "'":
            j = i + 1
            while j < n:
                if text[j] == "'" and j + 1 < n and text[j + 1] == "'":
                    j += 2
                elif text[j] == "'":
                    break
                else:
                    j += 1
            out.append("''")
            i = j + 1
        else:
            out.append(text[i])
            i += 1
    return "".join(out)


def ver_num(major, minor):
    return int(major) * 100 + int(minor)


def parse_version(expr, where):
    vmin, vmax = 0, None
    for op, major, minor in RE_VERSION.findall(expr or ""):
        if op == ">=":
            vmin = ver_num(major, minor)
        else:
            vmax = ver_num(major, minor)
    if expr and not RE_VERSION.search(expr):
        raise BuildError(f"{where}: bad version expression '{expr}'")
    return vmin, vmax


def lint_sql(text, where, requires, params_declared, allowlist, wrapped=False):
    errors = []
    try:
        text.encode("ascii")
    except UnicodeEncodeError:
        errors.append("non-ASCII characters (SQL*Plus without NLS_LANG turns them into '?')")
    for amp in re.finditer(r"&", text):
        i = amp.start()
        if not text.startswith("&&dbtun_", i) and not (i > 0 and text.startswith("&&dbtun_", i - 1)):
            errors.append("'&' outside &&dbtun_<param> (SQL*Plus would ask for input, even in comments)")
            break
    if "@" in text:
        errors.append("'@' is not allowed (db links, SQL*Plus script calls)")
    for line in text.splitlines():
        s = line.strip()
        if s in ("/", "."):
            errors.append(f"line '{s}' ends the SQL*Plus buffer")
        if line.startswith("#"):
            errors.append("line starts with '#' (SQL*Plus prefix command)")
    plain = strip_sql(text)
    depth = 0
    for ch in plain:
        depth += (ch == "(") - (ch == ")")
        if depth < 0:
            break
    if depth != 0:
        errors.append("unbalanced parentheses: extra ')'" if depth < 0 else "unbalanced parentheses: missing ')'")
    if not wrapped:
        if ";" in plain:
            errors.append("';' is not allowed: one statement, the wrapper ends it")
        first = re.match(r"\s*(\w+)", plain)
        if not first or first.group(1).lower() not in ("select", "with"):
            errors.append("a variant must start with SELECT or WITH")
    m = RE_FORBIDDEN.search(plain)
    if m:
        errors.append(f"forbidden word '{m.group(1)}' (read-only)")
    if RE_FOR_UPDATE.search(plain):
        errors.append("FOR UPDATE is not allowed")
    m = RE_SECRET.search(plain)
    if m:
        errors.append(f"secret column '{m.group(1)}' must not be selected")
    if RE_DIAG.search(plain) and "diag_pack" not in requires:
        errors.append("uses Diagnostics Pack objects: add requires: [diag_pack]")
    if RE_TUNING.search(plain) and "tuning_pack" not in requires:
        errors.append("uses Tuning Pack objects: add requires: [tuning_pack]")
    if RE_STATSPACK.search(plain) and "statspack" not in requires:
        errors.append("uses Statspack tables: add requires: [statspack]")
    if RE_ADVISOR.search(plain) and not {"diag_pack", "tuning_pack"} <= set(requires):
        errors.append("dba_advisor_* needs requires: [diag_pack, tuning_pack]")
    if re.search(r"\bx\$\w+", plain, re.I) and "sysdba" not in requires:
        errors.append("x$ tables need requires: [sysdba]")
    for obj in sorted({o.lower() for o in RE_OBJECTS.findall(plain)}):
        if obj not in allowlist:
            errors.append(f"'{obj}' is not in allowlist.txt")
    used = set(RE_PARAM.findall(text))
    for p in sorted(used - BUILTIN_PARAMS - set(params_declared)):
        errors.append(f"&&dbtun_{p} is neither built-in nor declared in params")
    if errors:
        raise BuildError(f"{where}:\n  - " + "\n  - ".join(errors))
    return sorted(used)


# --- PostgreSQL: тот же принцип, свои грабли psql ------------------------------------------------------------------
PG_FORBIDDEN_WORDS = FORBIDDEN_WORDS + ["into", "copy", "vacuum", "analyze", "analyse", "reindex", "cluster", "refresh",
                                        "notify", "listen", "unlisten", "prepare", "discard", "reset", "set", "do",
                                        "load", "import", "checkpoint", "comment", "security"]
RE_PG_FORBIDDEN = re.compile(r"\b(" + "|".join(PG_FORBIDDEN_WORDS) + r")\b", re.I)
RE_PG_FOR_LOCK = re.compile(r"\bfor\s+(update|share|no\s+key\s+update|key\s+share)\b", re.I)
# функции с побочным действием или исполнением чужого SQL; функции pg_* — только из allowlist.txt
RE_PG_FORBIDDEN_FN = re.compile(r"\b(set_config|txid_current\w*|pg_current_xact_id\w*|nextval|setval|lo_\w+|dblink\w*|"
                                r"\w*_to_xml\w*|xmlexists|query_to_\w+)\s*\(", re.I)
RE_PG_OBJECTS = re.compile(r"\b(pg_\w+|information_schema\.\w+)", re.I)
RE_PG_VARIABLE = re.compile(r"(?<!:):['\"]?[A-Za-z_]")          # :name — подстановка переменной psql
# параметр задания в варианте PostgreSQL — только литерал psql :'dbtun_<имя>' (psql сам экранирует значение); любая
# другая подстановка (:имя, :"имя", :'другое') — ошибка сборки. Ищется по тексту с литералами (без них :'…' не видно).
RE_PG_PARAM = re.compile(r":'dbtun_(\w+)'")
RE_PG_SUBST = re.compile(r"(?<![:\w]):['\"]")
# пароль pg_authid — только в условии (вердикт «способ хранения», «слабый»): IS [NOT] NULL, LIKE '…', IN (…)
RE_PG_SECRET_PREDICATE = re.compile(r"\b(?:\w+\.)?rolpassword\s+(?:is\s+(?:not\s+)?null\b|like\s+''|in\s*\()", re.I)
# объекты только для суперпользователя или pg_monitor: без requires проверка упала бы у обычного пользователя сбора
PG_PRIVILEGED = {"pg_authid": "superuser", "pg_hba_file_rules": "superuser", "pg_ls_waldir": "monitor",
                 "pg_ls_archive_statusdir": "monitor"}


def lint_pg_sql(text, where, requires, allowlist, wrapped=False, params_declared=()):
    """Вариант PostgreSQL: один SELECT/WITH, только чтение, объекты pg_* — из allowlist.txt; из подстановок psql —
    только параметр задания :'dbtun_<имя>' объявленного параметра. Возвращает использованные параметры."""
    errors = []
    try:
        text.encode("ascii")
    except UnicodeEncodeError:
        errors.append("non-ASCII characters (comments go to check.yaml)")
    used = []
    for name in RE_PG_PARAM.findall(text):
        if name in BUILTIN_PARAMS or name not in params_declared:
            errors.append(f":'dbtun_{name}' is not a declared job parameter")
        elif name not in used:
            used.append(name)
    masked = RE_PG_PARAM.sub("''", text)
    if RE_PG_SUBST.search(masked):
        errors.append("psql substitution other than :'dbtun_<param>' (a declared job parameter)")
    plain = strip_sql(masked)
    if re.search(r"\b[eE]''", plain):
        errors.append("E'' strings are not allowed (backslash escapes)")
    if "\\" in plain:
        errors.append("backslash outside a string literal (psql meta-command)")
    if RE_PG_VARIABLE.search(plain):
        errors.append("':name' is a psql variable substitution (parameters are not supported for PostgreSQL yet)")
    if "$$" in plain or re.search(r"\$\w*\$", plain):
        errors.append("dollar quoting is not allowed")
    depth = 0
    for ch in plain:
        depth += (ch == "(") - (ch == ")")
        if depth < 0:
            break
    if depth != 0:
        errors.append("unbalanced parentheses: extra ')'" if depth < 0 else "unbalanced parentheses: missing ')'")
    if not wrapped:
        if ";" in plain:
            errors.append("';' is not allowed: one statement, the wrapper ends it")
        first = re.match(r"\s*(\w+)", plain)
        if not first or first.group(1).lower() not in ("select", "with"):
            errors.append("a variant must start with SELECT or WITH")
    m = RE_PG_FORBIDDEN.search(plain)
    if m:
        errors.append(f"forbidden word '{m.group(1)}' (read-only)")
    if RE_PG_FOR_LOCK.search(plain):
        errors.append("FOR UPDATE/SHARE is not allowed")
    m = RE_PG_FORBIDDEN_FN.search(plain)
    if m:
        errors.append(f"function '{m.group(1)}' is not allowed (side effects or dynamic SQL)")
    m = RE_SECRET.search(RE_PG_SECRET_PREDICATE.sub(" ", plain))
    if m:
        errors.append(f"secret column '{m.group(1)}' must not be selected"
                      + (" (rolpassword only in a predicate: IS NULL, LIKE '…', IN (…))"
                         if m.group(1).lower() == "rolpassword" else ""))
    if re.search(r"\bpg_stat_statements\b", plain, re.I) and "ext:pg_stat_statements" not in requires:
        errors.append("uses pg_stat_statements: add requires: [ext:pg_stat_statements]")
    for obj, need in PG_PRIVILEGED.items():
        if re.search(rf"\b{obj}\b", plain, re.I) and need not in requires and "superuser" not in requires:
            errors.append(f"uses {obj}: add requires: [{need}]")
    for obj in sorted({o.lower() for o in RE_PG_OBJECTS.findall(plain)}):
        if obj not in allowlist:
            errors.append(f"'{obj}' is not in allowlist.txt")
    if errors:
        raise BuildError(f"{where}:\n  - " + "\n  - ".join(errors))
    return used


def wrap_expr_pg(col, expr=None):
    n, t = col["name"], col["type"]
    x = expr or f"q.{n}"
    if t in ("string", "bool"):
        size = col.get("max_len", 4000)
        return (f"coalesce(replace(replace(replace(replace(replace(substr(({x})::text, 1, {size}), "
                r"E'\\', E'\\\\'), chr(10), E'\\n'), chr(13), E'\\r'), chr(9), E'\\t'), chr(31), ' '), E'\\N')")
    if t == "int":
        return rf"coalesce(({x})::bigint::text, E'\\N')"
    if t == "number":
        return rf"coalesce(({x})::text, E'\\N')"
    if t == "time":
        return rf"""coalesce(to_char({x}, 'YYYY-MM-DD"T"HH24:MI:SS'), E'\\N')"""
    raise BuildError(f"unknown type {t}")


def wrap_variant_pg(check, variant_name, sql, version):
    """Обёртка PostgreSQL: те же строки R<US>…<US> и маркер конца; scope database — первой колонкой база сеанса."""
    body = "\n".join(line.rstrip() for line in sql.strip().splitlines() if line.strip())
    exprs = []
    if check["scope"] == "database":
        exprs.append(wrap_expr_pg(DATNAME, "current_database()"))
    exprs += [wrap_expr_pg(c) for c in check["columns"]]
    head = f"select 'R' || chr(31) || {exprs[0]}"
    rest = "".join(f"\n    || chr(31) || {e}" for e in exprs[1:])
    rest += "\n    || chr(31)"
    return (f"-- dbtun-collector {version}: {check['id']} / {variant_name} (generated, do not edit)\n"
            f"{head}{rest}\nfrom (\n{body}\n) q\nlimit {int(check['max_rows']) + 1};\n"
            f"select '#dbtun-end';\n")


def wrap_expr(col):
    n, t = col["name"], col["type"]
    if t in ("string", "bool"):
        size = col.get("max_len", 4000)
        return (f"nvl2(q.{n}, replace(replace(replace(replace(replace(substr(q.{n}, 1, {size}), "
                f"'\\', '\\\\'), chr(10), '\\n'), chr(13), '\\r'), chr(9), '\\t'), chr(31), ' '), '\\N')")
    if t in ("int", "number"):
        return f"nvl(to_char(q.{n}, 'TM9'), '\\N')"
    if t == "time":
        return f"nvl(to_char(q.{n}, 'YYYY-MM-DD\"T\"HH24:MI:SS'), '\\N')"
    raise BuildError(f"unknown type {t}")


def wrap_variant(check, variant_name, sql, version):
    body = "\n".join(line.rstrip() for line in sql.strip().splitlines() if line.strip())
    exprs = [wrap_expr(c) for c in check["columns"]]
    head = f"select 'R' || chr(31) || {exprs[0]}"
    rest = "".join(f"\n    || chr(31) || {e}" for e in exprs[1:])
    # завершающий разделитель: trimspool срезает пробелы в конце строки, т. е. в конце последнего поля
    rest += "\n    || chr(31)"
    return (f"-- dbtun-collector {version}: {check['id']} / {variant_name} (generated, do not edit)\n"
            f"{head}{rest}\nfrom (\n{body}\n) q\nwhere rownum <= {int(check['max_rows']) + 1};\n"
            f"select '#dbtun-end' from dual;\n")


def validate_check(check, pack_id, dbms, where):
    errors = []
    cid = check.get("id", "")
    if pack_id == "os":
        if not re.match(rf"^os\.({'|'.join(OS_GROUPS)})\.[a-z0-9_]+$", cid):
            errors.append(f"id '{cid}' must be os.<{'|'.join(OS_GROUPS)}>.<name>")
    else:
        prefix = DBMS_PREFIX[dbms]
        if not re.match(rf"^{prefix}\.{pack_id}\.[a-z0-9_]+$", cid):
            errors.append(f"id '{cid}' must be {prefix}.{pack_id}.<name>")
    for key in ("title", "schema", "scope", "timeout_s", "max_rows", "columns", "variants"):
        if key not in check:
            errors.append(f"missing '{key}'")
    if errors:
        raise BuildError(f"{where}: " + "; ".join(errors))
    names, total = set(), 0
    for col in check["columns"]:
        n = col.get("name", "")
        if not RE_COLNAME.match(n) or n in names:
            errors.append(f"bad or duplicate column name '{n}'")
        names.add(n)
        if col.get("type") not in TYPES:
            errors.append(f"{n}: bad type '{col.get('type')}'")
        cls = col.get("class", "")
        if not (cls in PLAIN_CLASSES or (cls.startswith("ident.") and cls[6:] in IDENT_KINDS)):
            errors.append(f"{n}: bad class '{cls}'")
        if col.get("type") in ("string", "bool"):
            if not isinstance(col.get("max_len"), int):
                errors.append(f"{n}: string column needs max_len")
            else:
                total += col["max_len"]
        if "unit" in col and col["unit"] not in UNITS:
            errors.append(f"{n}: bad unit '{col['unit']}'")
    for r in check.get("requires", []):
        if r not in REQUIRES and not (dbms == "postgres" and RE_EXT_REQ.match(r)):
            errors.append(f"bad requires '{r}'")
    params = check.get("params", [])
    if not isinstance(params, list):
        errors.append("params must be a list")
        params = []
    for prm in params:
        pn = prm.get("name", "") if isinstance(prm, dict) else ""
        if not RE_COLNAME.match(pn) or pn in BUILTIN_PARAMS:
            errors.append(f"param '{pn}': bad name or a built-in one")
            continue
        if set(prm) - {"name", "type", "item_pattern", "max_items"}:
            errors.append(f"param {pn}: unknown keys {sorted(set(prm) - {'name', 'type', 'item_pattern', 'max_items'})}")
        if prm.get("type") != "list":
            errors.append(f"param {pn}: type must be list")
        pat = str(prm.get("item_pattern", ""))
        if not RE_PARAM_PATTERN.match(pat):
            errors.append(f"param {pn}: item_pattern must be ^…$ of character classes and repeats only")
        elif re.search(r"[._]", re.sub(r"\[[^\]]*\]", "", pat)):
            errors.append(f"param {pn}: '.' and '_' only inside a character class ([.], [A-Za-z_])")
        else:
            try:
                re.compile(pat)
            except re.error as e:
                errors.append(f"param {pn}: bad item_pattern: {e}")
        mi = prm.get("max_items")
        if not isinstance(mi, int) or isinstance(mi, bool) or not 1 <= mi <= MAX_PARAM_ITEMS:
            errors.append(f"param {pn}: max_items must be 1..{MAX_PARAM_ITEMS}")
    if len(params) > 1:
        errors.append("one list parameter per check: the collector cuts it into portions (DEFINE <= 240)")
    if check["scope"] not in ("instance", "database"):
        errors.append(f"bad scope '{check['scope']}'")
    if check["scope"] == "database":
        if dbms != "postgres":
            errors.append("scope database is only for PostgreSQL (checks run in every database of the cluster)")
        if "datname" in names:
            errors.append("scope database: column datname is added by the build (current_database()), remove it")
        total += DATNAME["max_len"]
    if total > MAX_ROW_CHARS:
        errors.append(f"sum of max_len is {total} > {MAX_ROW_CHARS} (Oracle row concatenation limit)")
    for v in check["variants"]:
        when = v.get("when", {})
        if not when:
            errors.append(f"variant {v.get('file')}: missing when")
        for k in when:
            if k not in ("version", "edition", "cdb", "role", "requires", "os", "ext"):
                errors.append(f"variant {v.get('file')}: bad when key '{k}'")
        if "ext" in when:
            if dbms != "postgres" or not isinstance(when["ext"], dict):
                errors.append(f"variant {v.get('file')}: when.ext is a map extension -> version range, PostgreSQL only")
            else:
                for e in when["ext"]:
                    if f"ext:{e}" not in check.get("requires", []):
                        errors.append(f"variant {v.get('file')}: when.ext {e} needs requires: [ext:{e}] in the check")
        is_os = pack_id == "os"
        if is_os != str(v.get("file", "")).endswith(".sh"):
            errors.append(f"variant {v.get('file')}: OS checks have .sh variants, database checks — .sql")
        if is_os and when.get("os") not in OS_KINDS:
            errors.append(f"variant {v.get('file')}: OS variant needs when.os in {sorted(OS_KINDS)}")
        if not is_os and "os" in when:
            errors.append(f"variant {v.get('file')}: when.os is only for OS checks")
        for u in v.get("unavailable", []):
            if u not in names:
                errors.append(f"variant {v.get('file')}: unavailable column '{u}' is not in columns")
        for e in when.get("edition", []):
            if e not in EDITIONS:
                errors.append(f"variant {v.get('file')}: bad edition '{e}'")
        for r in when.get("requires", []):
            if r not in REQUIRES and not (dbms == "postgres" and RE_EXT_REQ.match(r)):
                errors.append(f"variant {v.get('file')}: bad requires '{r}'")
    if errors:
        raise BuildError(f"{where}:\n  - " + "\n  - ".join(errors))


def load_yaml(path):
    try:
        return yaml.safe_load(path.read_text())
    except yaml.YAMLError as e:
        raise BuildError(f"{path.relative_to(ROOT.parent)}: bad YAML: {e}")


def build(dbms, out_dir):
    version = (ROOT / "VERSION").read_text().strip()
    src = ROOT / dbms
    allowlist = {line.strip().lower() for line in (src / "allowlist.txt").read_text().splitlines()
                 if line.strip() and not line.startswith("#")}
    name = f"dbtun-collector-{dbms}-{version}"
    rel = out_dir / name
    if rel.exists():
        shutil.rmtree(rel)
    (rel / "checks").mkdir(parents=True)
    (rel / "lib").mkdir()
    (rel / "context").mkdir()

    index_rows, schemas, param_rows = [], {}, []
    packs = sorted(p for p in (src / "packs").iterdir() if (p / "pack.yaml").is_file())
    common = ROOT / "common" / "packs"
    if common.is_dir() and dbms in COMMON_PACKS_DBMS:
        packs += sorted(p for p in common.iterdir() if (p / "pack.yaml").is_file())
    for pack_dir in packs:
        pack = load_yaml(pack_dir / "pack.yaml")
        pack_id = pack["id"]
        dirs = {d.name: d for d in pack_dir.iterdir() if (d / "check.yaml").is_file()}
        order = pack.get("order", [])
        listed = [cid.split(".")[-1] for cid in order]
        missing = sorted(set(dirs) - set(listed))
        unknown = sorted(set(listed) - set(dirs))
        if missing or unknown:
            raise BuildError(f"{pack_dir}/pack.yaml: order is out of sync (missing {missing}, unknown {unknown})")
        for cid in order:
            cdir = dirs[cid.split(".")[-1]]
            where = str(cdir.relative_to(ROOT.parent))
            check = load_yaml(cdir / "check.yaml")
            if check.get("id") != cid:
                raise BuildError(f"{where}: id '{check.get('id')}' does not match pack order '{cid}'")
            only = check.get("dbms")
            if only is not None:
                if not isinstance(only, list) or set(only) - set(DBMS_PREFIX):
                    raise BuildError(f"{where}: dbms must be a list of {sorted(DBMS_PREFIX)}")
                if dbms not in only:
                    continue          # проверка ОС другой СУБД (listener.ora — только Oracle, бэкапы PostgreSQL — только PostgreSQL)
            validate_check(check, pack_id, dbms, where)
            check_req = check.get("requires", [])
            declared = [p["name"] for p in check.get("params", [])]
            param_rows += [[cid, p["name"], p["type"], str(p["max_items"]), p["item_pattern"]]
                           for p in check.get("params", [])]
            columns = ([DATNAME] if check["scope"] == "database" else []) + check["columns"]
            cols = ",".join(f"{c['name']}:{c['type']}" for c in columns)
            variants_meta = []
            (rel / "checks" / cid).mkdir()
            for v in check["variants"]:
                when = v.get("when", {})
                req = sorted(set(check_req) | set(when.get("requires", [])))
                for ext, expr in sorted(when.get("ext", {}).items()):
                    # версия расширения (pg_stat_statements 1.8 -> 108): колонки представления зависят от неё,
                    # а не от версии сервера (после pg_upgrade расширение остаётся старым до ALTER EXTENSION)
                    emin, emax = parse_version(expr, where)
                    req.append(f"extv:{ext}:{emin}:{emax or '-'}")
                if v["file"] == SAMPLE_VARIANT:
                    # строки готовит выборка до проверок; в индексе файл — «sample», в колонках — та же схема
                    if req != ["sample"]:
                        raise BuildError(f"{where}: variant 'sample' needs requires: [sample] and nothing else")
                    vmin, vmax = parse_version(when.get("version"), where)
                    index_rows.append([
                        cid, str(check["schema"]), pack_id, SAMPLE_VARIANT, SAMPLE_VARIANT, str(vmin),
                        str(vmax) if vmax else "-", "sample", "-", "-", "1" if check.get("mounted_ok") else "0",
                        str(check["timeout_s"]), str(check["max_rows"]), "-", cols])
                    if dbms == "postgres":
                        index_rows[-1].append(check["scope"])
                    variants_meta.append({"file": v["file"], "when": when, "unavailable": v.get("unavailable", [])})
                    continue
                vfile = cdir / v["file"]
                if not vfile.is_file():
                    raise BuildError(f"{where}: variant file {v['file']} not found")
                text = vfile.read_text()
                if pack_id == "os":
                    lint_sh(text, f"{where}/{v['file']}")
                    used = []
                    req = sorted(set(req) | {f"os:{when['os']}"})
                    vname = v["file"][:-3]
                    (rel / "checks" / cid / v["file"]).write_text(
                        f"# dbtun-collector {version}: {cid} / {vname} (generated, do not edit)\n{text}")
                elif dbms == "postgres":
                    used = lint_pg_sql(text, f"{where}/{v['file']}", req, allowlist, params_declared=declared)
                    if set(declared) - set(used):
                        raise BuildError(f"{where}/{v['file']}: declared params {sorted(set(declared) - set(used))} "
                                         "are not used (:'dbtun_<name>')")
                    vname = v["file"][:-4]
                    (rel / "checks" / cid / v["file"]).write_text(wrap_variant_pg(check, vname, text, version))
                else:
                    used = lint_sql(text, f"{where}/{v['file']}", req, declared, allowlist)
                    if set(declared) - set(used):
                        raise BuildError(f"{where}/{v['file']}: declared params {sorted(set(declared) - set(used))} "
                                         "are not used (&&dbtun_<name>)")
                    vname = v["file"][:-4] if v["file"].endswith(".sql") else v["file"]
                    (rel / "checks" / cid / v["file"]).write_text(wrap_variant(check, vname, text, version))
                vmin, vmax = parse_version(when.get("version"), where)
                cdb = when.get("cdb")
                index_rows.append([
                    cid, str(check["schema"]), pack_id, vname, f"checks/{cid}/{v['file']}",
                    str(vmin), str(vmax) if vmax else "-", ",".join(req) or "-",
                    ",".join(when.get("edition", [])) or "-",
                    "-" if cdb is None else ("true" if cdb else "false"),
                    "1" if check.get("mounted_ok") else "0",
                    str(check["timeout_s"]), str(check["max_rows"]), ",".join(used) or "-", cols])
                if dbms == "postgres":
                    index_rows[-1].append(check["scope"])     # instance — один раз, database — в каждой базе
                variants_meta.append({"file": v["file"], "when": when, "unavailable": v.get("unavailable", [])})
            schemas[cid] = {
                "title": check["title"], "pack": pack_id, "schema": check["schema"], "scope": check["scope"],
                "source": check.get("source"), "columns": columns, "variants": variants_meta,
                "notes": check.get("notes", [])}

    sample_dir = src / "sample"
    if sample_dir.is_dir():
        (rel / "sample").mkdir()
        for f in sorted(sample_dir.iterdir()):
            if f.suffix == ".sql" and dbms == "postgres":
                req = ["ext:pg_stat_statements"] if f.name.startswith("pgss") else []
                lint_pg_sql(f.read_text(), str(f.relative_to(ROOT.parent)), req, allowlist, wrapped=True)
            elif f.suffix == ".sql":
                lint_sql(f.read_text(), str(f.relative_to(ROOT.parent)), [], [], allowlist, wrapped=True)
            shutil.copy(f, rel / "sample" / f.name)
    for ctx in sorted((src / "context").glob("*.sql")):
        where = str(ctx.relative_to(ROOT.parent))
        if dbms == "postgres":
            req = ["ext:pg_stat_statements"] if "pgss" in ctx.name else []
            lint_pg_sql(ctx.read_text(), where, req, allowlist, wrapped=True)
        else:
            req = ["diag_pack"] if "awr" in ctx.name else ["statspack"] if "statspack" in ctx.name else []
            lint_sql(ctx.read_text(), where, req, [], allowlist, wrapped=True)
        shutil.copy(ctx, rel / "context" / ctx.name)
    for lib in sorted((ROOT / "common" / "lib").iterdir()):
        if lib.name.startswith("os") and dbms not in COMMON_PACKS_DBMS:
            continue
        if lib.suffix == ".sh" and lib.name.startswith("os"):
            lint_sh(lib.read_text(), str(lib.relative_to(ROOT.parent)))
        shutil.copy(lib, rel / "lib" / lib.name)
    shutil.copy(src / "collect.sh", rel / "collect.sh")
    (rel / "collect.sh").chmod(0o755)
    shutil.copy(ROOT / "VERSION", rel / "VERSION")
    if (ROOT / "README.md").is_file():
        shutil.copy(ROOT / "README.md", rel / "README.md")

    header = ("# check_id\tschema\tpack\tvariant\tfile\tvmin\tvmax\trequires\tedition\tcdb\tmounted_ok\t"
              "timeout_s\tmax_rows\tparams\tcolumns" + ("\tscope" if dbms == "postgres" else "") + "\n")
    (rel / "index.tsv").write_text(header + "".join("\t".join(r) + "\n" for r in index_rows))
    # параметры заданий (§6): collect.sh --job сверяет с ними имена, число и вид значений
    (rel / "params.tsv").write_text("# check_id\tname\ttype\tmax_items\titem_pattern\n" +
                                    "".join("\t".join(r) + "\n" for r in param_rows))
    schemas_text = json.dumps(
        {"format": "dbtun-schemas/1", "collector": {"dbms": dbms, "version": version}, "checks": schemas},
        ensure_ascii=False, indent=1) + "\n"
    (rel / "schemas.json").write_text(schemas_text)
    # Реестр выпусков dbtun-prep: схемы классов берутся оттуда, а не из каталога запуска (pseudonymization.md, 5).
    if dbms in REGISTRY_DBMS:
        registry = ROOT.parent / "agent" / "internal" / "registry" / "schemas"
        registry.mkdir(parents=True, exist_ok=True)
        (registry / f"{dbms}-{version}.json").write_text(schemas_text)

    files = sorted(p for p in rel.rglob("*") if p.is_file())
    sums = "".join(f"{hashlib.sha256(p.read_bytes()).hexdigest()}  {p.relative_to(rel)}\n" for p in files)
    (rel / "SHA256SUMS").write_text(sums)

    # Архив — байт в байт одинаковый при том же содержимом: время файлов и заголовка gzip — постоянное, права —
    # 0755 или 0644, без имени и владельца. Иначе каждая сборка (каждая выкладка сервиса) давала новый хеш той же
    # версии коллектора, и установщик, начавший скачивать до выкладки, видел расхождение с SHA256SUMS.
    tgz = out_dir / f"{name}.tar.gz"
    with open(tgz, "wb") as raw, gzip.GzipFile(filename="", mode="wb", fileobj=raw, mtime=0) as gz, \
            tarfile.open(fileobj=gz, mode="w", format=tarfile.PAX_FORMAT) as tar:
        for p in sorted(rel.rglob("*")):
            info = tar.gettarinfo(str(p), arcname=f"{name}/{p.relative_to(rel)}")
            info.uid = info.gid = 0
            info.uname = info.gname = ""
            info.mtime = ARCHIVE_MTIME
            info.mode = 0o755 if p.is_dir() or p.stat().st_mode & 0o111 else 0o644
            if p.is_file():
                with open(p, "rb") as fh:
                    tar.addfile(info, fh)
            else:
                tar.addfile(info)
    return rel, tgz, len(schemas), len(index_rows)


def main():
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("--dbms", default="oracle", choices=sorted(DBMS_PREFIX))
    ap.add_argument("--out", default=str(ROOT / "dist"))
    args = ap.parse_args()
    out = Path(args.out)
    out.mkdir(parents=True, exist_ok=True)
    try:
        rel, tgz, n_checks, n_variants = build(args.dbms, out)
    except BuildError as e:
        print(f"build failed: {e}", file=sys.stderr)
        return 1
    print(f"{n_checks} checks, {n_variants} variants -> {tgz}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
