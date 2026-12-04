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
order  by a.sample_id, a.instance_number, a.session_id
