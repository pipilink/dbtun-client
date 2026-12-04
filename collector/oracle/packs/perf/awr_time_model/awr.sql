select t.snap_id, t.instance_number, t.stat_name, t.value
from   dba_hist_sys_time_model t
where  t.dbid = &&dbtun_dbid
and    t.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap
order  by t.snap_id, t.instance_number, t.stat_name
