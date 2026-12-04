-- dbtun context: directories of database files for OS checks (v$ only, works on MOUNTED, 9.2+). Lines "P<US>role<US>dir".
select 'P' || chr(31) || 'datafile' || chr(31) || substr(name, 1, instr(name, '/', -1) - 1) from v$datafile where name like '/%' group by substr(name, 1, instr(name, '/', -1) - 1);
select 'P' || chr(31) || 'tempfile' || chr(31) || substr(name, 1, instr(name, '/', -1) - 1) from v$tempfile where name like '/%' group by substr(name, 1, instr(name, '/', -1) - 1);
select 'P' || chr(31) || 'redo' || chr(31) || substr(member, 1, instr(member, '/', -1) - 1) from v$logfile where member like '/%' group by substr(member, 1, instr(member, '/', -1) - 1);
select 'P' || chr(31) || 'control' || chr(31) || substr(name, 1, instr(name, '/', -1) - 1) from v$controlfile where name like '/%' group by substr(name, 1, instr(name, '/', -1) - 1);
select 'P' || chr(31) || decode(name, 'db_recovery_file_dest', 'fra', 'diagnostic_dest', 'diag', 'audit_file_dest', 'audit', 'background_dump_dest', 'trace', 'core_dump_dest', 'cdump', 'archive') || chr(31) || value from v$parameter where value is not null and (name in ('db_recovery_file_dest', 'diagnostic_dest', 'audit_file_dest', 'background_dump_dest', 'core_dump_dest', 'log_archive_dest', 'standby_archive_dest') or (name like 'log_archive_dest%' and name not like 'log_archive_dest_state%'));
select '#dbtun-end' from dual;
