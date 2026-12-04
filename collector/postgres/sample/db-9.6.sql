-- dbtun sample: pg_stat_database snapshot: cumulative counters per database
select 'T' || chr(31) || 'db' || chr(31) || '' || chr(31) || extract(epoch from clock_timestamp())::bigint;
select 'S'
    || chr(31) || 'db'
    || chr(31) || coalesce((d.datid)::text, '')
    || chr(31) || coalesce((coalesce(translate(d.datname, chr(9) || chr(10) || chr(13) || chr(31), '    '), ''))::text, '')
    || chr(31) || coalesce((d.xact_commit)::text, '')
    || chr(31) || coalesce((d.xact_rollback)::text, '')
    || chr(31) || coalesce((d.blks_read)::text, '')
    || chr(31) || coalesce((d.blks_hit)::text, '')
    || chr(31) || coalesce((d.tup_returned)::text, '')
    || chr(31) || coalesce((d.tup_fetched)::text, '')
    || chr(31) || coalesce((d.tup_inserted)::text, '')
    || chr(31) || coalesce((d.tup_updated)::text, '')
    || chr(31) || coalesce((d.tup_deleted)::text, '')
    || chr(31) || coalesce((d.temp_files)::text, '')
    || chr(31) || coalesce((d.temp_bytes)::text, '')
    || chr(31) || coalesce((d.deadlocks)::text, '')
    || chr(31) || coalesce((d.conflicts)::text, '')
    || chr(31) || coalesce((d.blk_read_time)::text, '')
    || chr(31) || coalesce((d.blk_write_time)::text, '')
    || chr(31) || coalesce((null::bigint)::text, '')
from pg_stat_database d
where d.datname is not null;
select '#dbtun-end';
