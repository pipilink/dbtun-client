select t.snap_id, t.instance_number, n.stat_name, t.value
from   perfstat.stats$osstat t, perfstat.stats$osstatname n
where  t.dbid = &&dbtun_dbid
and    t.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap
and    n.osstat_id = t.osstat_id
and    n.stat_name in ('NUM_CPUS', 'NUM_CPU_CORES', 'NUM_CPU_SOCKETS', 'PHYSICAL_MEMORY_BYTES', 'BUSY_TIME',
                       'IDLE_TIME', 'IOWAIT_TIME', 'USER_TIME', 'SYS_TIME', 'LOAD', 'VM_IN_BYTES', 'VM_OUT_BYTES')
order  by t.snap_id, t.instance_number, n.stat_name
