select s.facility, s.severity, s.error_code, s.timestamp event_time, s.message
from   v$dataguard_status s
where  s.severity in ('Warning', 'Error', 'Fatal')
and    s.timestamp >= sysdate - &&dbtun_window_days
order  by s.timestamp
