select a.sql_id, a.sql_plan_hash_value, a.sql_plan_line_id, a.sql_plan_operation, a.sql_plan_options,
       nvl(a.event, 'ON CPU') event, a.session_state, a.current_obj# current_obj, count(*) samples,
       min(a.sample_time) first_sample, max(a.sample_time) last_sample
from   v$active_session_history a
where  a.sql_id in (&&dbtun_sql_ids)
group  by a.sql_id, a.sql_plan_hash_value, a.sql_plan_line_id, a.sql_plan_operation, a.sql_plan_options,
       nvl(a.event, 'ON CPU'), a.session_state, a.current_obj#
order  by count(*) desc
