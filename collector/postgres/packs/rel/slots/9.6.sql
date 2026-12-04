select s.slot_name,
       s.plugin,
       s.slot_type,
       s.database as datname,
       null::text as temporary,
       s.active::text as active,
       pg_xlog_location_diff(c.lsn, s.restart_lsn)::bigint as retained_bytes,
       pg_xlog_location_diff(c.lsn, s.confirmed_flush_lsn)::bigint as confirmed_lag_bytes,
       age(s.xmin) as xmin_age,
       age(s.catalog_xmin) as catalog_xmin_age,
       null::text as wal_status,
       null::bigint as safe_wal_bytes,
       null::text as conflicting,
       null::text as invalidation_reason,
       null::timestamptz as inactive_since,
       null::bigint as inactive_s
from pg_replication_slots s,
     (select case when pg_is_in_recovery() then pg_last_xlog_receive_location()
                  else pg_current_xlog_location() end as lsn) c
order by s.slot_name
