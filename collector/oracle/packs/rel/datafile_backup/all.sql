select d.file# file_no, t.name tablespace_name, d.creation_time, d.status, d.enabled, d.unrecoverable_time,
       b.last_full, b.last_incr, c.last_copy,
       case when coalesce(b.last_full, b.last_incr, c.last_copy) is not null
            then greatest(nvl(b.last_full, to_date('1900-01-01', 'YYYY-MM-DD')),
                          nvl(b.last_incr, to_date('1900-01-01', 'YYYY-MM-DD')),
                          nvl(c.last_copy, to_date('1900-01-01', 'YYYY-MM-DD'))) end last_backup,
       k.status hot_status, k.time hot_time
from   v$datafile d, v$tablespace t, v$backup k,
       (select x.file#,
               max(case when nvl(x.incremental_level, 0) = 0 then x.completion_time end) last_full,
               max(case when x.incremental_level > 0 then x.completion_time end) last_incr
        from   v$backup_datafile x
        group  by x.file#) b,
       (select y.file#, max(y.completion_time) last_copy
        from   v$datafile_copy y
        where  y.status = 'A'
        group  by y.file#) c
where  t.ts# = d.ts#
and    b.file# (+) = d.file#
and    c.file# (+) = d.file#
and    k.file# (+) = d.file#
order  by d.file#
