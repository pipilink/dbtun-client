select r.pid,
       r.usename as user_name,
       r.application_name,
       host(r.client_addr) as client_addr,
       r.state,
       r.sync_state,
       r.sync_priority,
       r.backend_start,
       pg_wal_lsn_diff(c.lsn, r.sent_lsn)::bigint as sent_lag_bytes,
       pg_wal_lsn_diff(c.lsn, r.flush_lsn)::bigint as flush_lag_bytes,
       pg_wal_lsn_diff(c.lsn, r.replay_lsn)::bigint as replay_lag_bytes,
       extract(epoch from r.write_lag) as write_lag_s,
       extract(epoch from r.flush_lag) as flush_lag_s,
       extract(epoch from r.replay_lag) as replay_lag_s,
       extract(epoch from now() - r.reply_time)::bigint as reply_age_s
from pg_stat_replication r,
     (select case when pg_is_in_recovery() then pg_last_wal_receive_lsn() else pg_current_wal_lsn() end as lsn) c
order by r.application_name, r.pid
