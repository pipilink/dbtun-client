select r.rolname,
       r.rolcanlogin::text as login,
       r.rolsuper::text as super,
       r.rolcreaterole::text as createrole,
       r.rolcreatedb::text as createdb,
       r.rolreplication::text as replication,
       r.rolbypassrls::text as bypassrls,
       r.rolconnlimit as conn_limit,
       r.rolvaliduntil as valid_until,
       (r.oid < 16384)::text as builtin
from pg_roles r
order by r.rolname
