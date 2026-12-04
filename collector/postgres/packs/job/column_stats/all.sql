select w.sch as schema_name,
       w.tab as table_name,
       w.col as column_name,
       (a.attnum is not null)::text as column_found,
       (case when a.attnum is null then null
             else has_column_privilege(c.oid, a.attnum, 'SELECT') end)::text as readable,
       s.null_frac,
       s.n_distinct,
       s.correlation,
       s.most_common_freqs[1] as top_freq,
       coalesce(array_length(s.most_common_freqs, 1), 0) as mcv_count,
       c.reltuples::bigint as reltuples,
       t.n_live_tup,
       t.seq_scan,
       t.idx_scan,
       greatest(t.last_analyze, t.last_autoanalyze) as analyzed_at
from (select split_part(x, '.', 1) as sch, split_part(x, '.', 2) as tab, split_part(x, '.', 3) as col
      from unnest(string_to_array(:'dbtun_columns', ',')) as x) w
join pg_namespace n on n.nspname = w.sch
join pg_class c on c.relnamespace = n.oid and c.relname = w.tab and c.relkind in ('r', 'p', 'm')
left join pg_attribute a on a.attrelid = c.oid and a.attname = w.col and a.attnum > 0 and not a.attisdropped
left join pg_stats s on s.schemaname = w.sch and s.tablename = w.tab and s.attname = w.col and not s.inherited
left join pg_stat_user_tables t on t.relid = c.oid
