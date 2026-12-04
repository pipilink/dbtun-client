-- dbtun context: AWR window. Runs only when Diagnostics Pack is allowed.
select 'R' || chr(31) || 'begin_snap' || chr(31) || nvl(to_char(min(snap_id)), '-') from dba_hist_snapshot where dbid = &&dbtun_dbid and end_interval_time >= sysdate - &&dbtun_window_days;
select 'R' || chr(31) || 'end_snap' || chr(31) || nvl(to_char(max(snap_id)), '-') from dba_hist_snapshot where dbid = &&dbtun_dbid;
select 'R' || chr(31) || 'awr_oldest' || chr(31) || nvl(to_char(min(begin_interval_time), 'YYYY-MM-DD"T"HH24:MI:SS'), '-') from dba_hist_snapshot where dbid = &&dbtun_dbid;
select '#dbtun-end' from dual;
