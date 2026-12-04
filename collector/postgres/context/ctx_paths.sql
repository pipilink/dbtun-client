-- dbtun context: directories of the cluster for the OS checks (pack os, only on the database server). Rows
-- "P<US>role<US>directory": pgdata, pgwal (pg_xlog before 10), tablespace, pglog (logging_collector on), archive (only the
-- directory of %f in archive_command, never the command itself). pg_settings hides these settings without
-- superuser or pg_read_all_settings: then the rows are absent.
select 'P' || chr(31) || 'pgdata' || chr(31) || s.setting from pg_settings s where s.name = 'data_directory';
select 'P' || chr(31) || 'pgwal' || chr(31) || s.setting
       || case when current_setting('server_version_num')::int >= 100000 then '/pg_wal' else '/pg_xlog' end
from pg_settings s where s.name = 'data_directory';
select 'P' || chr(31) || 'tablespace' || chr(31) || pg_tablespace_location(t.oid)
from pg_tablespace t
where t.spcname not in ('pg_default', 'pg_global') and pg_tablespace_location(t.oid) like '/%';
select 'P' || chr(31) || 'pglog' || chr(31)
       || case when l.setting like '/%' then l.setting else d.setting || '/' || l.setting end
from pg_settings l, pg_settings d, pg_settings c
where l.name = 'log_directory' and d.name = 'data_directory' and c.name = 'logging_collector' and c.setting = 'on';
select 'P' || chr(31) || 'archive' || chr(31) || substring(a.setting from '(/[^ "%]+)/+%f')
from pg_settings a, pg_settings m
where a.name = 'archive_command' and m.name = 'archive_mode' and m.setting <> 'off'
  and substring(a.setting from '(/[^ "%]+)/+%f') is not null;
select '#dbtun-end';
