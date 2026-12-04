select n.nspname as schema_name,
       pg_get_userbyid(n.nspowner) as owner,
       exists (select 1 from aclexplode(coalesce(n.nspacl, acldefault('n', n.nspowner))) a
               where a.grantee = 0 and a.privilege_type = 'CREATE')::text as public_create,
       exists (select 1 from aclexplode(coalesce(n.nspacl, acldefault('n', n.nspowner))) a
               where a.grantee = 0 and a.privilege_type = 'USAGE')::text as public_usage,
       (select count(*) from pg_class c
        where c.relnamespace = n.oid and c.relkind in ('r', 'p', 'v', 'm', 'S', 'f')) as objects,
       (select count(distinct c.relowner) from pg_class c join pg_roles o on o.oid = c.relowner
        where c.relnamespace = n.oid and c.relkind in ('r', 'p', 'v', 'm', 'S', 'f')
          and not o.rolsuper and not pg_has_role(c.relowner, n.nspowner, 'MEMBER')
          and not exists (select 1 from pg_depend d
                          where d.classid = 'pg_class'::regclass and d.objid = c.oid and d.deptype = 'e')
       ) as other_owners
from pg_namespace n
where n.nspname !~ '^pg_' and n.nspname <> 'information_schema'
order by n.nspname
