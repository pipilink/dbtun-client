-- dbtun context: Statspack window. Runs only when Diagnostics Pack is not allowed and PERFSTAT.STATS$SNAPSHOT exists.
select 'R' || chr(31) || 'begin_snap' || chr(31) || nvl(to_char(min(snap_id)), '-') from perfstat.stats$snapshot where dbid = &&dbtun_dbid and snap_time >= sysdate - &&dbtun_window_days;
select 'R' || chr(31) || 'end_snap' || chr(31) || nvl(to_char(max(snap_id)), '-') from perfstat.stats$snapshot where dbid = &&dbtun_dbid;
select 'R' || chr(31) || 'awr_oldest' || chr(31) || nvl(to_char(min(snap_time), 'YYYY-MM-DD"T"HH24:MI:SS'), '-') from perfstat.stats$snapshot where dbid = &&dbtun_dbid;
select 'R' || chr(31) || 'sp_level' || chr(31) || nvl(to_char(min(snap_level)), '-') from perfstat.stats$snapshot where dbid = &&dbtun_dbid and snap_time >= sysdate - &&dbtun_window_days;
select '#dbtun-end' from dual;
