select s.snap_id, s.instance_number, s.obj# obj, s.dataobj# dataobj, o.owner, o.object_name,
       o.subobject_name, o.object_type, o.tablespace_name,
       s.logical_reads_delta logical_reads, s.physical_reads_delta physical_reads,
       s.physical_writes_delta physical_writes, s.physical_reads_direct_delta physical_reads_direct,
       s.db_block_changes_delta db_block_changes, s.buffer_busy_waits_delta buffer_busy_waits,
       s.itl_waits_delta itl_waits, s.row_lock_waits_delta row_lock_waits, s.table_scans_delta table_scans,
       s.space_used_delta space_used, s.space_allocated_delta space_allocated
from   dba_hist_seg_stat s, dba_hist_seg_stat_obj o
where  s.dbid = &&dbtun_dbid
and    s.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap
and    o.dbid (+) = s.dbid
and    o.ts# (+) = s.ts#
and    o.obj# (+) = s.obj#
and    o.dataobj# (+) = s.dataobj#
order  by s.snap_id, s.instance_number, s.obj#
