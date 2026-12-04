select n.nspname as schema_name,
       t.relname as table_name,
       i.relname as index_name,
       a.amname as access_method,
       x.indisunique::text as is_unique,
       x.indisprimary::text as is_primary,
       x.indisvalid::text as is_valid,
       (x.indpred is not null)::text as is_partial,
       (x.indexprs is not null)::text as is_expression,
       x.indnatts as columns,
       x.indnkeyatts as key_columns,
       i.relpages::bigint * current_setting('block_size')::int as index_bytes,
       s.idx_scan,
       s.idx_tup_read,
       s.idx_tup_fetch,
       (select k.contype::text from pg_constraint k
        where k.conindid = x.indexrelid and k.conrelid = x.indrelid and k.contype in ('p', 'u', 'x') limit 1)
           as constraint_type,
       null::timestamptz as last_idx_scan
from pg_index x
join pg_class i on i.oid = x.indexrelid
join pg_class t on t.oid = x.indrelid
join pg_namespace n on n.oid = t.relnamespace
join pg_am a on a.oid = i.relam
left join pg_stat_user_indexes s on s.indexrelid = x.indexrelid
where t.relkind in ('r', 'p', 'm')
  and n.nspname not in ('pg_catalog', 'information_schema')
  and n.nspname not like 'pg_toast%'
  and n.nspname not like 'pg_temp%'
order by i.relpages desc, n.nspname, i.relname
