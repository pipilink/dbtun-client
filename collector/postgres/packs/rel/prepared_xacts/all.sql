select p.gid,
       p.prepared,
       extract(epoch from now() - p.prepared)::bigint as age_s,
       p.owner as user_name,
       p.database as datname,
       age(p.transaction) as xid_age
from pg_prepared_xacts p
order by p.prepared
