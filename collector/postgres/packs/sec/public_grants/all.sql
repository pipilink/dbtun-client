select n.nspname as schema_name,
       c.relkind::text as relkind,
       a.privilege_type as privilege,
       count(*) as objects,
       min(c.relname::text) as example
from pg_class c
join pg_namespace n on n.oid = c.relnamespace
cross join lateral aclexplode(c.relacl) a
where c.relacl is not null
  and a.grantee = 0
  and c.relkind in ('r', 'p', 'v', 'm', 'S', 'f')
  and n.nspname !~ '^pg_' and n.nspname <> 'information_schema'
  and not exists (select 1 from pg_depend d
                  where d.classid = 'pg_class'::regclass and d.objid = c.oid and d.deptype = 'e')
group by n.nspname, c.relkind, a.privilege_type
order by n.nspname, c.relkind::text, a.privilege_type
