select n.nspname as schema_name,
       p.proname as function_name,
       o.rolname as owner,
       o.rolsuper::text as owner_super,
       exists (select 1 from aclexplode(coalesce(p.proacl, acldefault('f', p.proowner))) a
               where a.grantee = 0 and a.privilege_type = 'EXECUTE')::text as public_execute,
       exists (select 1 from unnest(p.proconfig) cfg(v) where left(cfg.v, 12) = 'search_path=')::text as search_path_set,
       l.lanname as language
from pg_proc p
join pg_namespace n on n.oid = p.pronamespace
join pg_roles o on o.oid = p.proowner
join pg_language l on l.oid = p.prolang
where p.prosecdef
  and n.nspname !~ '^pg_' and n.nspname <> 'information_schema'
  and not exists (select 1 from pg_depend d
                  where d.classid = 'pg_proc'::regclass and d.objid = p.oid and d.deptype = 'e')
order by n.nspname, p.proname
