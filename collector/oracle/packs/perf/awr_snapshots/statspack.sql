select s.snap_id, s.instance_number, s.begin_time, s.snap_time end_time, s.startup_time, s.snap_level,
       to_number(null) error_count, i.instance_name, i.host_name, i.version
from   (select x.snap_id, x.dbid, x.instance_number, x.snap_time, x.startup_time, x.snap_level,
               nvl(lag(x.snap_time) over (partition by x.dbid, x.instance_number, x.startup_time order by x.snap_id),
                   x.startup_time) begin_time
        from   perfstat.stats$snapshot x
        where  x.dbid = &&dbtun_dbid
        and    x.snap_id between (select nvl(max(p.snap_id), &&dbtun_begin_snap) from perfstat.stats$snapshot p
                         where  p.dbid = &&dbtun_dbid and p.snap_id < &&dbtun_begin_snap)
                         and &&dbtun_end_snap) s,
       perfstat.stats$database_instance i
where  s.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap
and    i.dbid (+) = s.dbid
and    i.instance_number (+) = s.instance_number
and    i.startup_time (+) = s.startup_time
order  by s.snap_id, s.instance_number
