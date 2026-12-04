-- dbtun context: ADR directories for OS checks (v$diag_info, 11.1+, works on MOUNTED). Lines "P<US>role<US>dir".
select 'P' || chr(31) || decode(name, 'Diag Trace', 'trace', 'Diag Incident', 'incident', 'Diag Cdump', 'cdump', 'ADR Base', 'adr') || chr(31) || value from v$diag_info where name in ('Diag Trace', 'Diag Incident', 'Diag Cdump', 'ADR Base') and value is not null;
select '#dbtun-end' from dual;
