select e.extname,
       e.extversion,
       n.nspname as schema_name,
       a.default_version
from pg_extension e
join pg_namespace n on n.oid = e.extnamespace
left join pg_available_extensions a on a.name = e.extname
order by e.extname
