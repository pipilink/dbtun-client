select n.nspname as schema_name,
       t.relname as table_name,
       i.relname as index_name,
       k.pos as position,
       case when k.attnum > 0 then a.attname end as column_name,
       (k.pos <= x.indnkeyatts)::text as is_key,
       case when k.pos <= x.indnkeyatts then
           (select case when oc.opcnamespace = 'pg_catalog'::regnamespace
                          or exists (select 1 from pg_depend e
                                     where e.classid = 'pg_opclass'::regclass and e.objid = oc.oid and e.deptype = 'e')
                        then oc.opcname::text else 'custom' end
            from pg_opclass oc where oc.oid = x.indclass[(k.pos - 1)::int]) end as opclass,
       case when k.pos <= x.indnkeyatts and x.indcollation[(k.pos - 1)::int] <> 0 then
           (select case when c.collnamespace = 'pg_catalog'::regnamespace then c.collname::text else 'custom' end
            from pg_collation c where c.oid = x.indcollation[(k.pos - 1)::int]) end as collation,
       case when k.pos <= x.indnkeyatts then
           case x.indoption[(k.pos - 1)::int] & 3 when 0 then 'ASC' when 1 then 'DESC NULLS LAST'
                                                  when 2 then 'ASC NULLS FIRST' else 'DESC' end end as sort_order
from pg_index x
join pg_class i on i.oid = x.indexrelid
join pg_class t on t.oid = x.indrelid
join pg_namespace n on n.oid = t.relnamespace
cross join lateral unnest(x.indkey::smallint[]) with ordinality as k(attnum, pos)
left join pg_attribute a on a.attrelid = x.indrelid and a.attnum = k.attnum
where t.relkind in ('r', 'p', 'm')
  and n.nspname not in ('pg_catalog', 'information_schema')
  and n.nspname not like 'pg_toast%'
  and n.nspname not like 'pg_temp%'
order by n.nspname, i.relname, k.pos
