select r.pid,
       r.usename as user_name,
       r.application_name,
       host(r.client_addr) as client_addr,
       r.state,
       r.sync_state,
       r.sync_priority,
       r.backend_start,
       pg_xlog_location_diff(c.lsn, r.sent_location)::bigint as sent_lag_bytes,
       pg_xlog_location_diff(c.lsn, r.flush_location)::bigint as flush_lag_bytes,
       pg_xlog_location_diff(c.lsn, r.replay_location)::bigint as replay_lag_bytes,
       null::numeric as write_lag_s,
       null::numeric as flush_lag_s,
       null::numeric as replay_lag_s,
       null::bigint as reply_age_s
from pg_stat_replication r,
     (select case when pg_is_in_recovery() then pg_last_xlog_receive_location()
                  else pg_current_xlog_location() end as lsn) c
order by r.application_name, r.pid
