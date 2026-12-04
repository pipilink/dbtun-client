-- dbtun sample: pg_stat_statements 1.11+ snapshot: cumulative counters per (userid, dbid, queryid[, toplevel]);
-- the client subtracts the first snapshot from the second (collector/postgres/sample/convert.awk)
select 'T' || chr(31) || 'stmt' || chr(31) || '' || chr(31) || extract(epoch from clock_timestamp())::bigint;
select 'S'
    || chr(31) || 'stmt'
    || chr(31) || coalesce((s.userid)::text, '')
    || chr(31) || coalesce((s.dbid)::text, '')
    || chr(31) || coalesce((s.queryid)::text, '')
    || chr(31) || coalesce((coalesce(translate(r.rolname, chr(9) || chr(10) || chr(13) || chr(31), '    '), ''))::text, '')
    || chr(31) || coalesce((coalesce(translate(d.datname, chr(9) || chr(10) || chr(13) || chr(31), '    '), ''))::text, '')
    || chr(31) || coalesce((s.toplevel::text)::text, '')
    || chr(31) || coalesce((s.calls)::text, '')
    || chr(31) || coalesce((s.plans)::text, '')
    || chr(31) || coalesce((s.total_exec_time)::text, '')
    || chr(31) || coalesce((s.total_plan_time)::text, '')
    || chr(31) || coalesce((s.rows)::text, '')
    || chr(31) || coalesce((s.shared_blks_hit)::text, '')
    || chr(31) || coalesce((s.shared_blks_read)::text, '')
    || chr(31) || coalesce((s.shared_blks_dirtied)::text, '')
    || chr(31) || coalesce((s.shared_blks_written)::text, '')
    || chr(31) || coalesce((s.temp_blks_read)::text, '')
    || chr(31) || coalesce((s.temp_blks_written)::text, '')
    || chr(31) || coalesce((s.shared_blk_read_time)::text, '')
    || chr(31) || coalesce((s.shared_blk_write_time)::text, '')
    || chr(31) || coalesce((s.wal_bytes)::text, '')
from pg_stat_statements s
left join pg_roles r on r.oid = s.userid
left join pg_database d on d.oid = s.dbid
where s.queryid is not null;
select '#dbtun-end';
