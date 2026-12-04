-- dbtun sample: sessions now (not idle), like one ASH sample: state, wait, query, transaction age, blocker
select 'A'
    || chr(31) || to_char(clock_timestamp(), 'YYYY-MM-DD"T"HH24:MI:SS')
    || chr(31) || coalesce((a.pid)::text, '')
    || chr(31) || coalesce((coalesce(translate(a.datname, chr(9) || chr(10) || chr(13) || chr(31), '    '), ''))::text, '')
    || chr(31) || coalesce((coalesce(translate(a.usename, chr(9) || chr(10) || chr(13) || chr(31), '    '), ''))::text, '')
    || chr(31) || coalesce((coalesce(translate(a.application_name, chr(9) || chr(10) || chr(13) || chr(31), '    '), ''))::text, '')
    || chr(31) || coalesce((a.backend_type)::text, '')
    || chr(31) || coalesce((a.state)::text, '')
    || chr(31) || coalesce((a.wait_event_type)::text, '')
    || chr(31) || coalesce((a.wait_event)::text, '')
    || chr(31) || coalesce((null::bigint)::text, '')
    || chr(31) || coalesce((extract(epoch from clock_timestamp() - a.xact_start)::bigint)::text, '')
    || chr(31) || coalesce((case when a.wait_event_type = 'Lock' then (pg_blocking_pids(a.pid))[1] end)::text, '')
from pg_stat_activity a
where a.pid <> pg_backend_pid() and a.state is not null and a.state <> 'idle' and a.backend_type in ('client backend', 'autovacuum worker', 'parallel worker');
select '#dbtun-end';
