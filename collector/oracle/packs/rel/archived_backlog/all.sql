select a.dest_id, a.standby_dest,
       sum(case when a.deleted = 'NO' and a.name is not null then 1 else 0 end) on_disk,
       sum(case when a.deleted = 'NO' and a.name is not null then a.blocks * a.block_size else 0 end) on_disk_bytes,
       min(case when a.deleted = 'NO' and a.name is not null then a.completion_time end) oldest_on_disk,
       sum(case when a.applied = 'NO' and a.completion_time >= sysdate - 7 then 1 else 0 end) not_applied,
       max(a.sequence#) last_seq,
       max(case when a.applied = 'YES' then a.sequence# end) last_applied_seq
from   v$archived_log a
group  by a.dest_id, a.standby_dest
order  by a.dest_id
