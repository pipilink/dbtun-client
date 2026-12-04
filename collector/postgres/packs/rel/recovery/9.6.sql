select pg_is_in_recovery()::text as in_recovery,
       case when pg_is_in_recovery()
            then pg_xlog_location_diff(pg_last_xlog_receive_location(),
                                       pg_last_xlog_replay_location())::bigint end as replay_behind_bytes,
       case when pg_is_in_recovery()
            then extract(epoch from now() - pg_last_xact_replay_timestamp())::bigint end as replay_age_s,
       case when pg_is_in_recovery()
            then case when pg_is_xlog_replay_paused() then 'paused' else 'not paused' end end as replay_paused,
       w.status as receiver_status,
       extract(epoch from now() - w.last_msg_receipt_time)::bigint as receiver_msg_age_s,
       pg_is_in_backup()::text as in_backup,
       extract(epoch from now() - pg_backup_start_time())::bigint as backup_age_s
from (select 1 as one) x
left join pg_stat_wal_receiver w on true
