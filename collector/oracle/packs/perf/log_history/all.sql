select h.thread# thread, h.sequence# sequence, h.first_time, h.first_change# first_change,
       h.next_change# next_change
from   v$log_history h
where  h.first_time >= sysdate - &&dbtun_window_days
order  by h.thread#, h.sequence#
