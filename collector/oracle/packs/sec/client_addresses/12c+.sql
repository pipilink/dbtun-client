select y.client_ip, case when y.client_ip is null then null
            when y.client_ip in ('0.0.0.0', '::', '*') then 'ANY'
            when y.client_ip like '*.%' then 'DOMAIN'
            when lower(y.client_ip) = 'localhost' or y.client_ip like '127.%' or y.client_ip = '::1' then 'LOOPBACK'
            when regexp_like(y.client_ip, '^(10[.]|192[.]168[.]|172[.](1[6-9]|2[0-9]|3[01])[.]|169[.]254[.])')
                 or regexp_like(lower(y.client_ip), '^(fe80|fc|fd)[0-9a-f]*:') then 'PRIVATE'
            when regexp_like(y.client_ip, '^[0-9]+[.][0-9]+[.][0-9]+[.][0-9]+$') or instr(y.client_ip, ':') > 0 then 'PUBLIC'
            else 'NAME' end ip_scope, y.username, sum(y.ok) logons, sum(y.bad) failed,
       min(y.t) first_time, max(y.t) last_time
from   (select regexp_substr(a.comment_text, 'HOST=([^)]+)', 1, 1, 'i', 1) client_ip, a.username,
               case when a.returncode = 0 then 1 else 0 end ok, case when a.returncode <> 0 then 1 else 0 end bad,
               a.timestamp t
        from   dba_audit_trail a
        where  a.timestamp >= sysdate - &&dbtun_window_days
        and    a.action_name in ('LOGON', 'LOGOFF', 'LOGOFF BY CLEANUP')
        union all
        select regexp_substr(u.authentication_type, 'HOST=([^)]+)', 1, 1, 'i', 1), u.dbusername,
               case when u.return_code = 0 then 1 else 0 end, case when u.return_code <> 0 then 1 else 0 end,
               cast(u.event_timestamp as date)
        from   unified_audit_trail u
        where  u.event_timestamp >= systimestamp - numtodsinterval(&&dbtun_window_days, 'DAY')
        and    u.action_name = 'LOGON') y
group  by y.client_ip, y.username
order  by sum(y.bad) desc, sum(y.ok) desc
