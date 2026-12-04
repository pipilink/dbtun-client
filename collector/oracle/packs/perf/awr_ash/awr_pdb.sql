-- PDB with its own AWR snapshots (12.2+): ASH of the PDB itself. When it is empty (manual snapshots taken in a PDB do
-- not move ASH to the history, and after an instance restart there may be no automatic snapshot yet), the rows of this
-- PDB from the CDB-level ASH history (AWR_ROOT_ACTIVE_SESS_HISTORY) for the same hours of the window.
select a.sample_id, a.sample_time, a.instance_number, a.session_id, a.session_serial# session_serial,
       a.session_type, a.user_id, a.sql_id, a.sql_child_number, a.sql_opname, a.sql_plan_hash_value,
       a.top_level_sql_id, a.plsql_entry_object_id, a.plsql_entry_subprogram_id,
       a.plsql_object_id, a.plsql_subprogram_id, a.event, a.wait_class, a.p1, a.p2, a.p3,
       a.session_state, a.time_waited, a.blocking_session_status, a.blocking_session,
       a.blocking_session_serial# blocking_session_serial, a.current_obj# current_obj,
       a.current_file# current_file, a.current_block# current_block,
       a.in_parse, a.in_hard_parse, a.in_sql_execution, a.in_plsql_execution,
       a.program, a.module, a.machine
from   dba_hist_active_sess_history a
where  a.dbid = &&dbtun_dbid
and    a.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap
union all
select r.sample_id, r.sample_time, r.instance_number, r.session_id, r.session_serial#,
       r.session_type, r.user_id, r.sql_id, r.sql_child_number, r.sql_opname, r.sql_plan_hash_value,
       r.top_level_sql_id, r.plsql_entry_object_id, r.plsql_entry_subprogram_id,
       r.plsql_object_id, r.plsql_subprogram_id, r.event, r.wait_class, r.p1, r.p2, r.p3,
       r.session_state, r.time_waited, r.blocking_session_status, r.blocking_session,
       r.blocking_session_serial#, r.current_obj#,
       r.current_file#, r.current_block#,
       r.in_parse, r.in_hard_parse, r.in_sql_execution, r.in_plsql_execution,
       r.program, r.module, r.machine
from   awr_root_active_sess_history r
where  r.con_id = to_number(sys_context('USERENV', 'CON_ID'))
and    r.sample_time >= (select min(s.begin_interval_time) from dba_hist_snapshot s
                         where s.dbid = &&dbtun_dbid and s.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap)
and    r.sample_time <= (select max(s.end_interval_time) from dba_hist_snapshot s
                         where s.dbid = &&dbtun_dbid and s.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap)
and    not exists (select 1 from dba_hist_active_sess_history a
                   where a.dbid = &&dbtun_dbid and a.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap)
order  by sample_id, instance_number, session_id
