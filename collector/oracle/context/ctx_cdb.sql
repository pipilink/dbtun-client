-- dbtun context: multitenant (12.1+)
select 'R' || chr(31) || 'cdb' || chr(31) || cdb from v$database;
select 'R' || chr(31) || 'con_name' || chr(31) || sys_context('USERENV', 'CON_NAME') from dual;
select '#dbtun-end' from dual;
