select a.usename as user_name,
       a.datname,
       case when a.client_port = -1 then 'local'
            when a.client_addr is null then 'unknown'
            when a.client_addr <<= inet '127.0.0.0/8' or a.client_addr = inet '::1' then 'loopback'
            when a.client_addr <<= any (array[inet '10.0.0.0/8', inet '172.16.0.0/12', inet '192.168.0.0/16',
                                              inet '100.64.0.0/10', inet '169.254.0.0/16', inet 'fc00::/7',
                                              inet 'fe80::/10']) then 'private'
            else 'public' end as addr_scope,
       coalesce(s.ssl, false)::text as ssl,
       s.version as ssl_version,
       coalesce(g.encrypted, false)::text as gss_encrypted,
       count(*) as sessions
from pg_stat_activity a
left join pg_stat_ssl s on s.pid = a.pid
left join pg_stat_gssapi g on g.pid = a.pid
where a.backend_type = 'client backend' and a.pid <> pg_backend_pid()
group by 1, 2, 3, 4, 5, 6
order by 1, 2, 3, 4, 5, 6
