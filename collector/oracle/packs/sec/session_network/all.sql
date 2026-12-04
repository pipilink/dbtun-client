select x.protocol, x.encrypted, x.checksummed, x.authentication_type, count(*) sessions
from   (select c.sid, c.serial#,
               max(case when c.network_service_banner like '%TCP/IP%' then 'TCP'
                        when c.network_service_banner like '%Bequeath%' then 'BEQ'
                        when c.network_service_banner like '%IPC%' then 'IPC' end) protocol,
               max(case when c.network_service_banner like '%Encryption service adapter%' then 'YES' else 'NO' end)
                   encrypted,
               max(case when c.network_service_banner like '%Crypto-checksumming service adapter%' then 'YES'
                        else 'NO' end) checksummed,
               max(c.authentication_type) authentication_type
        from   v$session_connect_info c, v$session s
        where  s.sid = c.sid
        and    s.serial# = c.serial#
        and    s.type = 'USER'
        group  by c.sid, c.serial#) x
group  by x.protocol, x.encrypted, x.checksummed, x.authentication_type
order  by count(*) desc
