-- dbtun context: base facts of the cluster and the session (PostgreSQL 9.6+)
select 'R' || chr(31) || 'version' || chr(31) || current_setting('server_version');
select 'R' || chr(31) || 'banner' || chr(31) || version();
select 'R' || chr(31) || 'in_recovery' || chr(31) || pg_is_in_recovery()::text;
select 'R' || chr(31) || 'db_name' || chr(31) || current_database();
select 'R' || chr(31) || 'cluster_name' || chr(31) || current_setting('cluster_name');
select 'R' || chr(31) || 'startup_time' || chr(31) || to_char(pg_postmaster_start_time(), 'YYYY-MM-DD"T"HH24:MI:SS');
select 'R' || chr(31) || 'server_tz' || chr(31) || coalesce(s.reset_val, '') from pg_settings s where s.name = 'TimeZone';
select 'R' || chr(31) || 'superuser' || chr(31) || r.rolsuper::text from pg_roles r where r.rolname = current_user;
select 'R' || chr(31) || 'monitor' || chr(31) || (count(*) > 0)::text from pg_roles r
where r.rolname in ('pg_monitor', 'pg_read_all_stats') and pg_has_role(current_user, r.oid, 'USAGE');
select 'R' || chr(31) || 'pgpro' || chr(31) || (count(*) > 0)::text from pg_proc p where p.proname = 'pgpro_version';
-- managed service of a cloud provider: its roles and functions (collect.sh --cloud overrides)
select 'R' || chr(31) || 'cloud' || chr(31) || case
    when exists (select 1 from pg_proc p where p.proname = 'aurora_version') then 'aurora'
    when exists (select 1 from pg_roles r where r.rolname in ('rdsadmin', 'rds_superuser')) then 'rds'
    when exists (select 1 from pg_roles r where r.rolname in ('cloudsqlsuperuser', 'cloudsqladmin')) then 'cloudsql'
    when exists (select 1 from pg_roles r where r.rolname in ('azure_pg_admin', 'azuresu', 'azure_superuser')) then 'azure'
    when exists (select 1 from pg_roles r where r.rolname in ('mdb_admin', 'mdb_replication', 'mdb_superuser')) then 'yandex'
    else '' end;
select 'R' || chr(31) || 'pgss_version' || chr(31) || e.extversion from pg_extension e
where e.extname = 'pg_stat_statements';
select 'R' || chr(31) || 'pgss_schema' || chr(31) || quote_ident(n.nspname) from pg_extension e
join pg_namespace n on n.oid = e.extnamespace where e.extname = 'pg_stat_statements';
select 'R' || chr(31) || 'stats_reset' || chr(31) || coalesce(to_char(b.stats_reset, 'YYYY-MM-DD"T"HH24:MI:SS'), '')
from pg_stat_bgwriter b;
select '#dbtun-end';
