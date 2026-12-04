select t.snap_id, t.instance_number, n.stat_name, t.value
from   perfstat.stats$sys_time_model t, perfstat.stats$time_model_statname n
where  t.dbid = &&dbtun_dbid
and    t.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap
and    n.stat_id = t.stat_id
order  by t.snap_id, t.instance_number, n.stat_name
