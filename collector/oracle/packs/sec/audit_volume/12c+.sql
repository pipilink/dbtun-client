select 'STANDARD' source,
       (select count(*) from dba_audit_trail a
        where  a.timestamp >= sysdate - &&dbtun_window_days and rownum <= 100001) records,
       (select count(*) from dba_audit_trail b where rownum <= 1) ever,
       (select max(c.timestamp) from dba_audit_trail c where c.timestamp >= sysdate - &&dbtun_window_days) last_time
from   dual
union all
select 'UNIFIED',
       (select count(*) from unified_audit_trail u
        where  u.event_timestamp >= systimestamp - numtodsinterval(&&dbtun_window_days, 'DAY') and rownum <= 100001),
       (select count(*) from unified_audit_trail v where rownum <= 1),
       (select cast(max(w.event_timestamp) as date) from unified_audit_trail w
        where  w.event_timestamp >= systimestamp - numtodsinterval(&&dbtun_window_days, 'DAY'))
from   dual
