-- dbtun context: cluster identifier from pg_control (may be revoked: then dbid is unknown)
select 'R' || chr(31) || 'dbid' || chr(31) || c.system_identifier::text from pg_control_system() c;
select '#dbtun-end';
