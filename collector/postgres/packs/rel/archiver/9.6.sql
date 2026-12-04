select a.archived_count,
       a.last_archived_wal,
       a.last_archived_time,
       extract(epoch from now() - a.last_archived_time)::bigint as archived_age_s,
       a.failed_count,
       a.last_failed_wal,
       a.last_failed_time,
       extract(epoch from now() - a.last_failed_time)::bigint as failed_age_s,
       case when pg_is_in_recovery() then null else pg_xlogfile_name(pg_current_xlog_location()) end as current_wal,
       a.stats_reset,
       extract(epoch from now() - coalesce(a.stats_reset, pg_postmaster_start_time()))::bigint as stats_age_s
from pg_stat_archiver a
