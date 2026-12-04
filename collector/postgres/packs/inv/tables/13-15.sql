select n.nspname as schema_name,
       c.relname as table_name,
       c.relkind::text as relkind,
       c.relpersistence::text as persistence,
       c.relispartition::text as is_partition,
       c.relpages::bigint * current_setting('block_size')::int as table_bytes,
       coalesce(t.relpages, 0)::bigint * current_setting('block_size')::int as toast_bytes,
       (select coalesce(sum(i.relpages), 0) from pg_index x join pg_class i on i.oid = x.indexrelid
        where x.indrelid = c.oid)::bigint * current_setting('block_size')::int as index_bytes,
       c.reltuples::bigint as reltuples,
       s.n_live_tup,
       s.n_dead_tup,
       s.n_mod_since_analyze,
       s.n_ins_since_vacuum as n_ins_since_vacuum,
       s.seq_scan,
       s.seq_tup_read,
       s.idx_scan,
       s.idx_tup_fetch,
       s.n_tup_ins,
       s.n_tup_upd,
       s.n_tup_del,
       s.n_tup_hot_upd,
       s.last_vacuum,
       s.last_autovacuum,
       s.last_analyze,
       s.last_autoanalyze,
       s.vacuum_count,
       s.autovacuum_count,
       s.analyze_count,
       s.autoanalyze_count,
       case when c.relkind in ('r', 'm') then greatest(age(c.relfrozenxid), coalesce(age(t.relfrozenxid), 0)) end
           as frozen_xid_age,
       (select o.option_value from pg_options_to_table(c.reloptions) o where o.option_name = 'autovacuum_enabled')
           as autovacuum_enabled,
       array_to_string(c.reloptions, ',') as reloptions,
       (exists (select 1 from pg_constraint k where k.conrelid = c.oid and k.contype = 'p'))::text as has_pk,
       null::timestamptz as last_seq_scan,
       null::timestamptz as last_idx_scan
from pg_class c
join pg_namespace n on n.oid = c.relnamespace
left join pg_class t on t.oid = c.reltoastrelid
left join pg_stat_user_tables s on s.relid = c.oid
where c.relkind in ('r', 'p', 'm')
  and n.nspname not in ('pg_catalog', 'information_schema')
  and n.nspname not like 'pg_toast%'
  and n.nspname not like 'pg_temp%'
order by c.relpages + coalesce(t.relpages, 0) desc, n.nspname, c.relname
