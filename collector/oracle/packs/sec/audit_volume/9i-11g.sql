select 'STANDARD' source,
       (select count(*) from dba_audit_trail a
        where  a.timestamp >= sysdate - &&dbtun_window_days and rownum <= 100001) records,
       (select count(*) from dba_audit_trail b where rownum <= 1) ever,
       (select max(c.timestamp) from dba_audit_trail c where c.timestamp >= sysdate - &&dbtun_window_days) last_time
from   dual
