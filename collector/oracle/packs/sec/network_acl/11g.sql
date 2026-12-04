select z.host, case when z.host is null then null
            when z.host in ('0.0.0.0', '::', '*') then 'ANY'
            when z.host like '*.%' then 'DOMAIN'
            when lower(z.host) = 'localhost' or z.host like '127.%' or z.host = '::1' then 'LOOPBACK'
            when regexp_like(z.host, '^(10[.]|192[.]168[.]|172[.](1[6-9]|2[0-9]|3[01])[.]|169[.]254[.])')
                 or regexp_like(lower(z.host), '^(fe80|fc|fd)[0-9a-f]*:') then 'PRIVATE'
            when regexp_like(z.host, '^[0-9]+[.][0-9]+[.][0-9]+[.][0-9]+$') or instr(z.host, ':') > 0 then 'PUBLIC'
            else 'NAME' end host_scope, z.lower_port, z.upper_port, z.principal, z.privilege, z.grant_type
from   (select n.host, n.lower_port, n.upper_port, p.principal, upper(p.privilege) privilege,
               decode(p.is_grant, 'true', 'GRANT', 'DENY') grant_type
        from   dba_network_acls n, dba_network_acl_privileges p
        where  p.acl = n.acl) z
order  by z.host, z.principal
