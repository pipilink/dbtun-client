select c.sql_id, c.child_number, c.bind_mismatch, c.optimizer_mismatch, c.optimizer_mode_mismatch,
       c.stats_row_mismatch, c.roll_invalid_mismatch, c.load_optimizer_stats,
       cast(null as varchar2(1)) bind_equiv_failure, cast(null as varchar2(1)) use_feedback_stats
from   v$sql_shared_cursor c
where  c.sql_id in (&&dbtun_sql_ids)
order  by c.sql_id, c.child_number
