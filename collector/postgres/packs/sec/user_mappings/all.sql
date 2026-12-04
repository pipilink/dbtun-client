select s.srvname as server_name,
       w.fdwname as fdw,
       u.usename as user_name,
       (u.umuser = 0)::text as for_public,
       case when u.umoptions is null then null
            else exists (select 1 from unnest(u.umoptions) o(v) where left(o.v, 9) = 'password=')::text end as has_password
from pg_user_mappings u
join pg_foreign_server s on s.oid = u.srvid
join pg_foreign_data_wrapper w on w.oid = s.srvfdw
order by s.srvname, u.usename
