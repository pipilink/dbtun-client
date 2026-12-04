select h.line_number,
       h.type as conn_type,
       case when d.v in ('all', 'sameuser', 'samerole', 'samegroup', 'replication') then d.v
            when d.v like '@%' then 'file'
            when d.v like '/%' then 'regex' end as db_kw,
       case when d.v not in ('all', 'sameuser', 'samerole', 'samegroup', 'replication')
             and d.v not like '@%' and d.v not like '/%' then d.v end as datname,
       case when u.v = 'all' then 'all'
            when u.v like '+%' then 'group'
            when u.v like '@%' then 'file'
            when u.v like '/%' then 'regex' end as user_kw,
       case when u.v = 'all' or u.v like '@%' or u.v like '/%' then null
            else ltrim(u.v, '+') end as user_name,
       case when h.type = 'local' then 'local'
            when h.address is null then null
            when h.address = 'all' then 'any'
            when h.address in ('samehost', 'samenet') then h.address
            when h.address !~ '^[0-9A-Fa-f:.]+$' then 'hostname'
            when h.netmask in ('0.0.0.0', '::') then 'any'
            when h.address::inet <<= inet '127.0.0.0/8' or h.address::inet = inet '::1' then 'loopback'
            when h.address::inet <<= any (array[inet '10.0.0.0/8', inet '172.16.0.0/12', inet '192.168.0.0/16',
                                                inet '100.64.0.0/10', inet '169.254.0.0/16', inet 'fc00::/7',
                                                inet 'fe80::/10']) then 'private'
            else 'public' end as addr_scope,
       h.auth_method,
       (h.error is not null)::text as has_error
from pg_hba_file_rules h
left join lateral unnest(h.database) d(v) on true
left join lateral unnest(h.user_name) u(v) on true
order by h.line_number, d.v, u.v
