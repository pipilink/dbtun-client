select z.host, case when z.host is null then null
            when z.host in ('0.0.0.0', '::', '*') then 'ANY'
            when z.host like '*.%' then 'DOMAIN'
            when lower(z.host) = 'localhost' or z.host like '127.%' or z.host = '::1' then 'LOOPBACK'
            when regexp_like(z.host, '^(10[.]|192[.]168[.]|172[.](1[6-9]|2[0-9]|3[01])[.]|169[.]254[.])')
                 or regexp_like(lower(z.host), '^(fe80|fc|fd)[0-9a-f]*:') then 'PRIVATE'
            when regexp_like(z.host, '^[0-9]+[.][0-9]+[.][0-9]+[.][0-9]+$') or instr(z.host, ':') > 0 then 'PUBLIC'
            else 'NAME' end host_scope, z.lower_port, z.upper_port, z.principal, z.privilege, z.grant_type
from   (select h.host, h.lower_port, h.upper_port, h.principal, upper(h.privilege) privilege, h.grant_type
        from   dba_host_aces h) z
order  by z.host, z.principal
