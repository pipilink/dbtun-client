-- dbtun context: base facts from v$ only (works on MOUNTED, 9.2+)
select 'R' || chr(31) || 'version' || chr(31) || version from v$instance;
select 'R' || chr(31) || 'banner' || chr(31) || banner from v$version where banner like 'Oracle%' and rownum = 1;
select 'R' || chr(31) || 'open_mode' || chr(31) || open_mode from v$database;
select 'R' || chr(31) || 'role' || chr(31) || database_role from v$database;
select 'R' || chr(31) || 'dbid' || chr(31) || to_char(dbid) from v$database;
select 'R' || chr(31) || 'db_name' || chr(31) || name from v$database;
select 'R' || chr(31) || 'instance_name' || chr(31) || instance_name from v$instance;
select 'R' || chr(31) || 'host_name' || chr(31) || host_name from v$instance;
select 'R' || chr(31) || 'startup_time' || chr(31) || to_char(startup_time, 'YYYY-MM-DD"T"HH24:MI:SS') from v$instance;
select 'R' || chr(31) || 'db_tz' || chr(31) || to_char(systimestamp, 'TZH:TZM') from dual;
select '#dbtun-end' from dual;
