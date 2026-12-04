-- dbtun context: facts that need an open database (10.1+)
select 'R' || chr(31) || 'isdba' || chr(31) || sys_context('USERENV', 'ISDBA') from dual;
select 'R' || chr(31) || 'pack_access' || chr(31) || nvl(max(value), '-') from v$parameter where name = 'control_management_pack_access';
select 'R' || chr(31) || 'statspack' || chr(31) || to_char(count(*)) from dba_tables where owner = 'PERFSTAT' and table_name = 'STATS$SNAPSHOT';
select 'R' || chr(31) || 'platform' || chr(31) || platform_name from v$database;
select '#dbtun-end' from dual;
