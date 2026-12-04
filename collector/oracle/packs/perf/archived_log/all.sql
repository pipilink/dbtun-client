select a.thread# thread, a.sequence# sequence, a.dest_id, a.first_time, a.next_time, a.completion_time,
       a.blocks, a.block_size, a.standby_dest, a.archived, a.applied, a.deleted, a.status
from   v$archived_log a
where  a.first_time >= sysdate - &&dbtun_window_days
order  by a.thread#, a.sequence#, a.dest_id
