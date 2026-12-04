select e.snap_id, e.instance_number, e.event event_name, n.wait_class,
       e.total_waits, e.total_timeouts, e.time_waited_micro,
       null total_waits_fg, null time_waited_micro_fg
from   perfstat.stats$system_event e, v$event_name n
where  e.dbid = &&dbtun_dbid
and    e.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap
and    n.name (+) = e.event
and    nvl(n.wait_class, '-') <> 'Idle'
order  by e.snap_id, e.instance_number, e.event
