select s.snap_id, s.instance_number, s.begin_interval_time begin_time, s.end_interval_time end_time,
       s.startup_time, s.snap_level, s.error_count, i.instance_name, i.host_name, i.version
from   dba_hist_snapshot s, dba_hist_database_instance i
where  s.dbid = &&dbtun_dbid
and    s.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap
and    i.dbid (+) = s.dbid
and    i.instance_number (+) = s.instance_number
and    i.startup_time (+) = s.startup_time
order  by s.snap_id, s.instance_number
