select r.rolname as role_name,
       m.rolname as member,
       a.admin_option::text as admin_option,
       (r.oid < 16384)::text as role_builtin
from pg_auth_members a
join pg_roles r on r.oid = a.roleid
join pg_roles m on m.oid = a.member
order by r.rolname, m.rolname
