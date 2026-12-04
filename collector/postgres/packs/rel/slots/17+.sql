select s.slot_name,
       s.plugin,
       s.slot_type,
       s.database as datname,
       s.temporary::text as temporary,
       s.active::text as active,
       pg_wal_lsn_diff(c.lsn, s.restart_lsn)::bigint as retained_bytes,
       pg_wal_lsn_diff(c.lsn, s.confirmed_flush_lsn)::bigint as confirmed_lag_bytes,
       age(s.xmin) as xmin_age,
       age(s.catalog_xmin) as catalog_xmin_age,
       s.wal_status,
       s.safe_wal_size as safe_wal_bytes,
       s.conflicting::text as conflicting,
       s.invalidation_reason,
       s.inactive_since,
       extract(epoch from now() - s.inactive_since)::bigint as inactive_s
from pg_replication_slots s,
     (select case when pg_is_in_recovery() then pg_last_wal_receive_lsn() else pg_current_wal_lsn() end as lsn) c
order by s.slot_name
