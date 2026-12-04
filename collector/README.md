# dbtun-collector

Офлайн-коллектор: выполняет на сервере базы только проверки на чтение и пишет каталог запуска — `manifest.json`
и `data/*.jsonl`. Формат — [docs/spec/check-pack-format.md](../docs/spec/check-pack-format.md). Каталог запуска содержит
настоящие имена и наружу не отправляется: в сервис уходит только архив после `dbtun-prep`.

## Сборка и тесты (у разработчика)

```bash
python3 collector/build/build.py          # -> collector/dist/dbtun-collector-oracle-<версия>.tar.gz
python3 collector/build/build.py --dbms postgres   # -> dbtun-collector-postgres-<версия>.tar.gz
/bin/bash collector/tests/run.sh          # без СУБД: конвертер, анализатор, collect.sh с поддельными sqlplus и psql;
                                          # на Linux — ещё проверки ОС по дереву образцов collector/tests/os_root
```

Проверка — это каталог `collector/oracle/packs/<пакет>/<имя>/` с файлом `check.yaml` и SQL-вариантами. Сборщик
останавливается на любом нарушении правил: запись, `&`, `@`, объект вне `allowlist.txt`, AWR без
`requires: [diag_pack]`, колонка без класса.

## Запуск на сервере

Нужны bash 3.0+, awk, sed и sqlplus в `PATH` (окружение пользователя oracle). Python, jq и perl не нужны.

```bash
tar xzf dbtun-collector-oracle-0.1.13.tar.gz && cd dbtun-collector-oracle-0.1.13
./collect.sh --list --diag-pack yes --tuning-pack yes          # что будет выполнено; ничего не запускает
./collect.sh --diag-pack yes --tuning-pack yes --window-days 7 --out ~/dbtun/runs
```

- `--diag-pack yes` — только если Diagnostics Pack куплен (в Free 23ai/26ai он входит в лицензию; в XE, SE, PE его нет).
  Даже при `yes` AWR и ASH не читаются, если `control_management_pack_access` не содержит `DIAGNOSTIC`.
- Без Diagnostics Pack, если в базе установлен Statspack (схема `PERFSTAT`), те же проверки `awr_*` читают его
  таблицы (с 0.1.5): снимки, время, ожидания, статистика SQL (дельты между соседними снимками), тексты, планы
  (уровень снимков 6+). ASH в Statspack нет. В манифесте — `window.source: statspack` и наименьший уровень снимков.
- Без AWR и без Statspack (SE, XE, EE без Diagnostics Pack) коллектор с 0.1.7 сам снимает дельты: 10 минут
  (`--sample auto`) один сеанс только на чтение — накопительные `v$sys_time_model`, `v$system_event`, `v$sysstat`,
  `v$osstat`, `v$sqlstats` в начале и в конце, активные сеансы `v$session` раз в 10 с; проверки `awr_*` получают эти
  дельты в своих схемах (снимки 1 и 2), тексты и планы — из `v$sql` и `v$sql_plan`. `--sample 15` — 15 минут (и вместо
  Statspack), `--sample 30s` — секунды, `--sample 0` — без выборки. В манифесте — `window.source: sample`. Снимать —
  в часы обычной нагрузки: выборка видит только эти минуты.
- По умолчанию подключение `/ as sysdba`. Другие варианты — `--connect /@alias` (wallet) или `--connect user@alias`
  с паролем в `DBTUN_PASSWORD`; вместо алиаса — EZConnect (с 0.1.12): `--connect 'sys@//localhost:1521/APP as sysdba'`.
  Пароль не попадает ни в аргументы процесса, ни в файлы: `/` до `@` — отказ. Каждая проверка — отдельный сеанс,
  поэтому медленное подключение (алиас, который долго разрешается) умножается на число проверок.
- Каждая проверка выполняется в отдельном sqlplus внутри `set transaction read only`, с тайм-аутом. Если проверка
  упала, остальные продолжают работу. Код выхода: 0 — всё ок, 1 — есть ошибки (подробности в `log/<проверка>.err`),
  2 — нет подключения.
- Многоарендная база (12.2+): к PDB подключаются по алиасу (`--connect 'sys@APP as sysdba'`). Если у PDB свои
  снимки AWR (`awr_pdb_autoflush_enabled`), запросы AWR идут по её `CON_DBID`, в манифесте — `window.awr_scope: pdb`
  (с 0.1.4; раньше коллектор брал dbid всей CDB и видел один снимок).
- Пакет `rel` (надёжность, с 0.1.5): задания RMAN и бэкап каждого файла данных, FRA, табличные пространства от потолка
  autoextend, направления архивации и Data Guard, архивы на диске, повреждённые блоки, файлы redo и контрольные,
  ошибки ORA- из alert.log (11g+, `v$diag_alert_ext`), настройки RMAN. Только чтение, как и остальное.
- Пакет `sec` (безопасность, с 0.1.5): учётные записи (состояние, тип аутентификации, последний вход), пароли по
  умолчанию (сверку делает сама база), парольные профили, роли, сильные роли и системные привилегии, файл паролей,
  EXECUTE у PUBLIC на рискованные пакеты SYS и кто их использует, аудит, история обновлений, db links. Пароли и
  хеши не читаются.
- Сеть из базы (пакет `sec`): адреса listener (`v$listener_network`), шифрование сеансов на момент сбора
  (`v$session_connect_info`), входы и неудачные входы по адресам клиентов из аудита, сетевые ACL. Класс адреса
  (все интерфейсы, loopback, частный, публичный) коллектор считает сам: адрес после `dbtun-prep` — псевдоним.
  `listener.ora`, `sqlnet.ora` и порты — пакет `os` (ниже).
- Объём журналов аудита (`ora.sec.audit_volume`): записей за окно с пределом 100 000 и есть ли записи вообще — в
  традиционном и едином журнале; журналы в файлах ОС из базы не видны.
- Пакет `os` (сервер базы, Linux, с 0.1.6; исходники — `collector/common/packs/os`, общие для Oracle и PostgreSQL):
  паспорт сервера (ОС, ядро, CPU, память и swap, THP, HugePages, лимиты процесса `ora_pmon_<SID>`), listener.ora и
  sqlnet.ora (параметры по записям, права на файлы, адреса listener), открытые порты (`/proc/net/tcp`), место и inode
  на файловых системах с файлами данных, redo, архивами, FRA, аудитом, дампами и ПО, объём и возраст журналов (аудит,
  трассировка, core, listener, выгрузки `.dmp`), задания cron, похожие на бэкап (только признаки: инструменты,
  расписание, «упоминает каталоги базы», «есть BEGIN BACKUP», «есть пароль»; текст команд не уходит).
  - Только на сервере базы: `--os auto` (по умолчанию) — если `hostname` совпадает с `v$instance.host_name`, иначе
    пропуск `not_db_host`; `--os yes` — выполнить всё равно, `--os no` — не выполнять; не Linux — `no_os_access`.
  - От пользователя oracle, без root: чужие crontab и процессы других пользователей не видны. Нужны GNU coreutils
    (`stat -c`, `df -P`); `find` не обязателен (без него — `ls -lA --time-style=+%s`), `ss` — только для имени процесса.
  - Вариант — фрагмент bash с функцией `check`; строки — `emit` или awk с `$AWK_LIB` (`lib/os.sh`). Сборщик пропускает
    только чтение: без команд записи, процессов, сети и СУБД, вывод только в stdout (раздел 3.5 спецификации).
- Советники памяти и литералы (с 0.1.8): `ora.perf.memory_advice` — `v$db_cache_advice` (пул DEFAULT), `v$sga_target_advice`,
  `v$memory_target_advice`, `v$pga_target_advice`, `v$shared_pool_advice` (строка на размер) и текущие `v$sgainfo`,
  `v$pgastat`; `ora.perf.literal_sql` — семейства курсоров `v$sqlarea` одной `force_matching_signature` с разными
  литералами (от 10 курсоров, 200 самых больших). Обе — `v$`, без Diagnostics Pack, при любом источнике; счётчик
  `session cursor cache hits` — в `awr_sysstat` (AWR, Statspack, выборка).
- Публикация статистики (с 0.1.9): `ora.inv.stats_prefs` — глобальная `PUBLISH` (`dbms_stats.get_prefs`), число таблиц
  схемы с `PUBLISH = FALSE` (`dba_tab_stat_prefs`) и с отложенной статистикой (`dba_tab_pending_stats`, последний
  сбор); 11g+.
- Таймеры systemd и агенты бэкапа (с 0.1.10): `os.rel.cron_jobs` берёт и включённые таймеры systemd (ссылки
  в `/etc/systemd/system/*.wants` и `~/.config/systemd/user/*.wants`; файлы юнитов — напрямую, без `systemctl` и root:
  `Unit=`, `ExecStart` с дополнениями `*.d/*.conf`, `User=`, `OnCalendar`), признак BEGIN BACKUP — вне строк-комментариев;
  `os.rel.backup_agents` — агенты систем бэкапа по каталогам установки: процесс службы (`/proc/<pid>/comm`), библиотека
  SBT модуля Oracle, версия (NetBackup); конфигурация агентов не читается. `ora.rel.rman_config` — колонка `sbt`:
  производитель ленты по библиотеке и `ENV` (до псевдонимизации).
- Режим BEGIN BACKUP (с 0.1.11): `ora.rel.datafile_backup` — колонки `hot_status` и `hot_time` из `v$backup`: файл
  сейчас в режиме (ACTIVE) и начало последнего BEGIN BACKUP (остаётся после END BACKUP и перезапуска экземпляра,
  NULL — ни разу; проверено на 19c и 26ai). В CDB из PDB видны только её файлы.
- Дата создания учётной записи (с 0.1.12): `ora.sec.accounts` — колонка `created` (`dba_users.created`, все версии):
  учётка, созданная меньше порога назад и ещё ни разу не входившая, не считается заброшенной.
- Контейнер сеанса (с 0.1.13): в манифесте `target.container` — имя PDB или `CDB$ROOT` (вне CDB — `null`). В PDB
  `v$database` отдаёт DBID и имя CDB, поэтому без контейнера снимки двух PDB одного CDB в сервисе не различить.
- `--list`, оборванный конвейером (`./collect.sh --list | head`), убирает временный каталог (с 0.1.8, `trap`).
- `--checks id1,id2` запускает только перечисленные проверки (дозапуск), `--exclude` — всё, кроме перечисленных.
- `DBTUN_TIMEOUT_CAP=60` ограничивает тайм-аут каждой проверки сверху: удобно для пробного прогона.
- С 0.1.19 — база в контейнере (`lib/container.sh`, обе СУБД): `--docker NAME` или `--podman NAME` на хосте — коллектор
  копируется во временный каталог контейнера (`docker cp`), работает там от `oracle` или `postgres` (`--exec-user`;
  PostgreSQL без `--connect` — роль из `POSTGRES_USER` контейнера, база `postgres`), каталог запуска возвращается в
  `--out`, временный удаляется (`trap`); пароли — `-e ИМЯ` (значение из окружения хоста); `DBTUN_DOCKER` — команда
  вместо docker. Нет bash в контейнере — отказ с подсказкой. `target.runtime` — тип среды (`docker`, `podman`,
  `kubernetes`, `container`) по `/.dockerenv`, `/run/.containerenv`, `KUBERNETES_SERVICE_HOST`, cgroup (или
  `DBTUN_RUNTIME` от запуска с хоста). Тесты — `tests/fake_docker.sh`.
- С 0.1.26 — **точечный сбор PostgreSQL** (`--job`, `--jobs` у `collect.sh` PostgreSQL; разбор задания — общий,
  `lib/common.sh: job_load`): пакет `job` — `pg.job.statements` (queryid в pg_stat_statements) и `pg.job.column_stats`
  (pg_stats колонки «схема.таблица.колонка», есть ли таблица и колонка, `has_column_privilege`; значения колонок не
  собираются); параметры — `-v dbtun_<имя>=…`, в варианте только `:'dbtun_<имя>'` (сборщик проверяет); значение с
  запятой или псевдонимом — отказ (имена раскрывает `dbtun-prep job` или `pull`); блок `db` — системный идентификатор,
  другой кластер — код 4.
- С 0.1.25 — **задания, забранные сервером** (`--jobs DIR`, `lib/common.sh: jobs_main`): каждый `DIR/j-….json` —
  этим же `collect.sh` с `--job`; с `--send` сначала `dbtun-prep pull --jobs-only` (задания своих баз, одна строка для
  cron); собрано (код 0 или 1) — в `DIR/done/`. Блок `db` задания (настоящие DBID и PDB, пишет `dbtun-prep`) сверяется
  с `v$database.dbid` и контейнером сеанса: другая база — код 4, каталог не создаётся, файл остаётся.
- С 0.1.24 — `ora.job.sql_ash`: ASH SQL задания по строкам плана, ожиданиям и объектам (`v$active_session_history`,
  `requires: [diag_pack]` — без лицензии пропуск `no_license`); проверено на 19c.
- С 0.1.23 — **точечный сбор по заданию сервиса** (`--job FILE`, Oracle, раздел 6 `docs/spec/check-pack-format.md`):
  пакет `job` (`ora.job.sql_cursors`, `sql_shared_cursor`, `sql_binds`, `sql_plan_cache` — кеш курсоров, без значений
  и имён bind) с параметром `sql_ids` (`params` в `check.yaml`: `type: list`, `item_pattern`, `max_items`; сборка
  пишет `params.tsv`); задание (`dbtun-job/1`) разбирает `lib/job.awk` (JSON → «путь<TAB>значение», без jq), каждое
  значение — `grep -E` по шаблону выпуска, неизвестное поле, проверка, параметр или старый выпуск — отказ всего
  задания (код 2); список подставляется порциями по 14 (`DEFINE` ≤ 240), строки порций объединяются; в манифесте —
  `kind: targeted`, `baseline_run`, `job {id, snapshot}`. Проверки с параметром задания без `--job` не выполняются и
  в манифест не попадают. `--docker` копирует файл задания в контейнер. Проверено на 19c и Free 26ai.
- С 0.1.22 — `--send` (обе СУБД, `lib/common.sh: send_run`): после сбора `dbtun-prep pack <запуск> --out <родитель>
  --send --delete-raw` — одна команда для cron; `dbtun-prep` — из того же комплекта (`kit/<версия>/dbtun-prep`), иначе
  `PATH`, `DBTUN_PREP` — свой путь; `--keep-raw` — не удалять сырой каталог, `--allow-http` — стенд по http. С
  `--docker` — упаковка на хосте после возврата каталога, `--send` в контейнер не передаётся. Код: без ошибок упаковки —
  код сбора; иначе код `dbtun-prep` (3 — сервис недоступен, архив остался), 2 — `dbtun-prep` не найден.
- С 0.1.21 — ASH у PDB со своими снимками AWR: вариант `awr_pdb.sql` (требование `awr_pdb` — `window.awr_scope = pdb`):
  своя история ASH, а если она пуста, — строки этой PDB из истории ASH уровня CDB (`awr_root_active_sess_history`) за
  часы окна. Ручные снимки в PDB ASH не сохраняют: после перезапуска экземпляра стенд 19c на x86 терял FK без индекса и
  вызовы из PL/SQL (40 из 42), с вариантом — 42 из 42. Анализатор знает `awr_root_*`, `awr_pdb_*`, `awr_cdb_*`
  (Diagnostics Pack, список разрешённых).
- С 0.1.20 — `pg.inv.ind_columns`: класс операторов, колляция и порядок каждой ключевой колонки (`opclass`,
  `collation`, `sort_order`; `pg_opclass` и `pg_collation` — в списке разрешённых). Имена из `pg_catalog` и расширений
  уходят как есть, свои — `custom`. По ним правило дублей отличает индекс Django `_like` (`varchar_pattern_ops`) от
  обычного.

## PostgreSQL (с 23.11.2026, Phase 2)

`collector/postgres/` — тот же формат, psql вместо sqlplus, 9.6–19 (спецификация — раздел 5.9). С 0.1.14 схемы
выпуска — в реестре `dbtun-prep` (0.1.30 готовит архивы PostgreSQL), выпуск — в комплекте программ: установщик
кладёт его в `~/dbtun/current/collector-pg`, запуск — `dbtun-collect-pg`. Правила — `rules/postgres`.

```bash
tar xzf dbtun-collector-postgres-0.1.18.tar.gz && cd dbtun-collector-postgres-0.1.18
./collect.sh --list                                        # от postgres: сокет и пользователь ОС
./collect.sh --out ~/dbtun/runs
./collect.sh --connect 'host=db01 port=5432 user=dbtun dbname=postgres' --out ~/dbtun/runs   # пароль — ~/.pgpass
```

- Подключаться к базе, где создано `pg_stat_statements` (обычно `postgres`): представление показывает весь кластер.
  Без расширения или без библиотеки в `shared_preload_libraries` проверки запросов пропускаются (`no_extension`).
- Проверки уровня базы (расширения, таблицы, индексы, ключи) выполняются в каждой базе кластера, куда можно
  подключиться; `--databases app,crm` — только в этих. Ошибка в одной базе не отменяет данные других.
- Пользователь сбора: суперпользователь или роль с `pg_monitor` и `CONNECT` к базам. Без `pg_monitor` чужие запросы
  и сеансы видны как `<insufficient privilege>`.
- Каждая проверка — отдельный psql в `BEGIN TRANSACTION READ ONLY` с `statement_timeout` и `lock_timeout`; размеры
  таблиц — по `relpages`, без блокировок таблиц.
- Пакеты: `inv` — 8 проверок (кластер, параметры, базы, расширения, таблицы, индексы и их колонки, ключи), `perf` — 6
  (`pg_stat_statements` и тексты, статистика баз, контрольные точки, WAL, сеансы); с 0.1.15 `rel` — 6 (архив WAL,
  каталог `pg_wal` и `.ready`, реплики, слоты, восстановление на реплике и монопольный бэкап, подготовленные
  транзакции) и `sec` — 9 (роли, пароли — способ хранения и вердикт «слабый», членство, `pg_hba.conf`, права схем и
  PUBLIC, функции SECURITY DEFINER, сопоставления FDW, шифрование подключений).
- Секреты наружу не выходят и в SQL: `rolpassword` — только в условии (анализатор `lint_pg_sql` пропускает
  `IS NULL`, `LIKE '…'`, `IN (…)`, наружу — вердикт), `pg_hba_file_rules.options` и `umoptions` не выбираются, адреса
  `pg_hba.conf` и сеансов заменены областью (local, loopback, private, public, any). `pg_authid` и
  `pg_hba_file_rules` — только с `requires: [superuser]`, `pg_ls_waldir`/`pg_ls_archive_statusdir` — с `[monitor]`:
  без прав проверка пропускается (`no_privilege`), а не падает.
- Возраст — секундами от сервера: `xact_age_s`, `state_age_s` у сеансов, `stats_age_s` у статистики баз (0.1.14);
  параметры, которые ставит сеанс сбора, — значением сервера (`reset_val`, `source = reset`).
- С 0.1.18 — облачный провайдер (`--cloud auto|no|NAME`, `target.cloud`: по ролям и функциям провайдера в
  `ctx_base.sql`; в облаке пакет `os` — `skipped`, `cloud`) и редакция Postgres Pro (`ctx_pgpro.sql`,
  `target.variant`).
- С 0.1.17 — выборка (`--sample auto|N|Ns`, по умолчанию 10 минут): два снимка `pg_stat_statements`,
  `pg_stat_database`, `pg_stat_user_tables` каждой базы и `pg_stat_activity` раз в 10 с (`sample/*.sql`), разницу
  считает `sample/convert.awk`; проверки `pg.perf.statements_delta`, `tables_delta`, `db_stats_delta`,
  `activity_samples` (вариант `sample`).
- С 0.1.16 — пакет `os` (общий с Oracle, раздел 3.5 спецификации): `--os auto|yes|no`, только на сервере базы
  (сокет, `localhost` или имя этого хоста), каталоги — `context/ctx_paths.sql`; 7 проверок, из них `os.rel.pg_backups`
  — бэкапы pgBackRest, WAL-G, pg_probackup командами списка (`lib/os.sh`: `JSON_FLAT`, `INI_FLAT`, `backup_dirs`).
  Проверки listener.ora — только в выпуске Oracle (`dbms: [oracle]` в `check.yaml`).
- Стенд: `stand/pg.sh pg16` (сервисы `pg96`…`pg19`, профиль `pg` в `stand/compose.yaml`; заложенные проблемы
  надёжности и безопасности — `stand/postgres/relsec.sql`), реплика — `stand/pg_replica.sh pg16 start|lag|collect|stop`.
