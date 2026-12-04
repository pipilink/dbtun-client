select x.type, x.protocol, x.port, x.host,
       case when x.host is null then null
            when x.host in ('0.0.0.0', '::', '*') then 'ANY'
            when x.host like '*.%' then 'DOMAIN'
            when lower(x.host) = 'localhost' or x.host like '127.%' or x.host = '::1' then 'LOOPBACK'
            when regexp_like(x.host, '^(10[.]|192[.]168[.]|172[.](1[6-9]|2[0-9]|3[01])[.]|169[.]254[.])')
                 or regexp_like(lower(x.host), '^(fe80|fc|fd)[0-9a-f]*:') then 'PRIVATE'
            when regexp_like(x.host, '^[0-9]+[.][0-9]+[.][0-9]+[.][0-9]+$') or instr(x.host, ':') > 0 then 'PUBLIC'
            else 'NAME' end host_scope
from   (select l.type,
               upper(regexp_substr(l.value, 'PROTOCOL=([A-Za-z]+)', 1, 1, 'i', 1)) protocol,
               to_number(regexp_substr(l.value, 'PORT=([0-9]+)', 1, 1, 'i', 1)) port,
               regexp_substr(l.value, 'HOST=([^)]+)', 1, 1, 'i', 1) host
        from   v$listener_network l
        where  l.type like '%LISTENER%') x
order  by x.type, x.port
