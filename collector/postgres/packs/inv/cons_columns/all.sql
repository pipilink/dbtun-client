select n.nspname as schema_name,
       t.relname as table_name,
       k.conname as constraint_name,
       k.contype::text as con_type,
       c.pos as position,
       a.attname as column_name,
       rn.nspname as ref_schema,
       r.relname as ref_table,
       ra.attname as ref_column,
       k.convalidated::text as validated
from pg_constraint k
join pg_class t on t.oid = k.conrelid
join pg_namespace n on n.oid = t.relnamespace
cross join lateral unnest(k.conkey) with ordinality as c(attnum, pos)
left join pg_attribute a on a.attrelid = k.conrelid and a.attnum = c.attnum
left join pg_class r on r.oid = k.confrelid
left join pg_namespace rn on rn.oid = r.relnamespace
left join pg_attribute ra on ra.attrelid = k.confrelid and ra.attnum = k.confkey[c.pos::int]
where k.contype in ('p', 'u', 'f')
  and n.nspname not in ('pg_catalog', 'information_schema')
  and n.nspname not like 'pg_toast%'
  and n.nspname not like 'pg_temp%'
order by n.nspname, t.relname, k.conname, c.pos
