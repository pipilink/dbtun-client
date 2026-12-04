select l.group# group_no, l.thread# thread, l.sequence# sequence, l.bytes, l.members, l.archived, l.status,
       'ONLINE' log_type
from   v$log l
union all
select s.group#, s.thread#, s.sequence#, s.bytes, null, s.archived, s.status, 'STANDBY'
from   v$standby_log s
order  by 8, 2, 1
