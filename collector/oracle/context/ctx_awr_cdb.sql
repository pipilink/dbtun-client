-- dbtun context: AWR of a PDB (12.2+). PDB-level snapshots are stored under CON_DBID, not the CDB dbid.
-- Runs only when Diagnostics Pack is allowed and the target is a CDB; empty when the PDB has no own snapshots.
select 'R' || chr(31) || 'awr_dbid' || chr(31) || to_char(max(dbid)) from dba_hist_snapshot where dbid = to_number(sys_context('USERENV', 'CON_DBID')) and sys_context('USERENV', 'CON_NAME') <> 'CDB$ROOT';
select '#dbtun-end' from dual;
