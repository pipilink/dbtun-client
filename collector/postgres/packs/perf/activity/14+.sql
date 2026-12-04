select a.pid,
       a.datname,
       a.usename as user_name,
       a.application_name,
       host(a.client_addr) as client_addr,
       a.backend_type as backend_type,
       a.state,
       a.wait_event_type,
       a.wait_event,
       a.backend_start,
       a.xact_start,
       a.query_start,
       a.state_change,
       extract(epoch from now() - a.xact_start)::bigint as xact_age_s,
       extract(epoch from now() - a.state_change)::bigint as state_age_s,
       age(a.backend_xmin) as xmin_age,
       case when a.wait_event_type = 'Lock' then cardinality(pg_blocking_pids(a.pid)) end as blocked_by,
       case when a.wait_event_type = 'Lock' then (pg_blocking_pids(a.pid))[1] end as blocker_pid,
       a.query_id::text as query_id,
       a.query
from pg_stat_activity a
where a.pid <> pg_backend_pid()
order by a.backend_start nulls first, a.pid
