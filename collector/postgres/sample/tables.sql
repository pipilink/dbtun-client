-- dbtun sample: pg_stat_user_tables snapshot of the session database: cumulative counters per table
select 'T' || chr(31) || 'tab' || chr(31) || translate(current_database(), chr(9) || chr(10) || chr(13) || chr(31), '    ') || chr(31) || extract(epoch from clock_timestamp())::bigint;
select 'S'
    || chr(31) || 'tab'
    || chr(31) || coalesce((t.relid)::text, '')
    || chr(31) || coalesce((translate(t.schemaname, chr(9) || chr(10) || chr(13) || chr(31), '    '))::text, '')
    || chr(31) || coalesce((translate(t.relname, chr(9) || chr(10) || chr(13) || chr(31), '    '))::text, '')
    || chr(31) || coalesce((t.seq_scan)::text, '')
    || chr(31) || coalesce((t.seq_tup_read)::text, '')
    || chr(31) || coalesce((coalesce(t.idx_scan, 0))::text, '')
    || chr(31) || coalesce((coalesce(t.idx_tup_fetch, 0))::text, '')
    || chr(31) || coalesce((t.n_tup_ins)::text, '')
    || chr(31) || coalesce((t.n_tup_upd)::text, '')
    || chr(31) || coalesce((t.n_tup_del)::text, '')
    || chr(31) || coalesce((t.n_tup_hot_upd)::text, '')
    || chr(31) || coalesce((t.n_live_tup)::text, '')
    || chr(31) || coalesce((t.n_dead_tup)::text, '')
    || chr(31) || coalesce((t.autovacuum_count)::text, '')
    || chr(31) || coalesce((t.autoanalyze_count)::text, '')
from pg_stat_user_tables t;
select '#dbtun-end';
