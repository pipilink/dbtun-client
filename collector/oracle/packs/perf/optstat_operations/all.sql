select o.operation, o.target, o.start_time, o.end_time
from   dba_optstat_operations o
where  o.start_time >= systimestamp - numtodsinterval(&&dbtun_window_days, 'DAY')
order  by o.start_time
