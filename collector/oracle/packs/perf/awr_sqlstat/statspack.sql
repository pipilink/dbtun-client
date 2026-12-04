select d.snap_id, d.instance_number, d.sql_id, u.plan_hash_value, d.force_matching_signature,
       to_char(null) parsing_schema_name, d.module, d.sql_profile, u.cost optimizer_cost, d.version_count,
       d.sharable_mem,
       d.executions - decode(d.rst, 1, 0, nvl(d.p_executions, 0)) executions,
       d.elapsed_time - decode(d.rst, 1, 0, nvl(d.p_elapsed_time, 0)) elapsed_us,
       d.cpu_time - decode(d.rst, 1, 0, nvl(d.p_cpu_time, 0)) cpu_us,
       d.user_io_wait_time - decode(d.rst, 1, 0, nvl(d.p_user_io_wait_time, 0)) iowait_us,
       d.cluster_wait_time - decode(d.rst, 1, 0, nvl(d.p_cluster_wait_time, 0)) clwait_us,
       d.application_wait_time - decode(d.rst, 1, 0, nvl(d.p_application_wait_time, 0)) apwait_us,
       d.concurrency_wait_time - decode(d.rst, 1, 0, nvl(d.p_concurrency_wait_time, 0)) ccwait_us,
       d.plsql_exec_time - decode(d.rst, 1, 0, nvl(d.p_plsql_exec_time, 0)) plsexec_us,
       d.buffer_gets - decode(d.rst, 1, 0, nvl(d.p_buffer_gets, 0)) buffer_gets,
       d.disk_reads - decode(d.rst, 1, 0, nvl(d.p_disk_reads, 0)) disk_reads,
       d.rows_processed - decode(d.rst, 1, 0, nvl(d.p_rows_processed, 0)) rows_processed,
       d.parse_calls - decode(d.rst, 1, 0, nvl(d.p_parse_calls, 0)) parse_calls,
       d.fetches - decode(d.rst, 1, 0, nvl(d.p_fetches, 0)) fetches,
       d.sorts - decode(d.rst, 1, 0, nvl(d.p_sorts, 0)) sorts,
       d.loads - decode(d.rst, 1, 0, nvl(d.p_loads, 0)) loads,
       d.invalidations - decode(d.rst, 1, 0, nvl(d.p_invalidations, 0)) invalidations,
       d.px_servers_executions - decode(d.rst, 1, 0, nvl(d.p_px_servers_executions, 0)) px_execs,
       d.program_id, d.program_line
from   (select x.*,
               case when x.executions < x.p_executions or x.elapsed_time < x.p_elapsed_time then 1 else 0 end rst
        from   (select s.snap_id, s.dbid, s.instance_number, s.old_hash_value, s.text_subset, s.sql_id,
                       s.force_matching_signature, s.module, s.sql_profile, s.version_count, s.sharable_mem,
                       s.program_id, s.program_line# program_line,
               s.executions, lag(s.executions) over (partition by s.dbid, s.instance_number, n.startup_time, s.old_hash_value, s.text_subset, s.address order by s.snap_id) p_executions,
               s.elapsed_time, lag(s.elapsed_time) over (partition by s.dbid, s.instance_number, n.startup_time, s.old_hash_value, s.text_subset, s.address order by s.snap_id) p_elapsed_time,
               s.cpu_time, lag(s.cpu_time) over (partition by s.dbid, s.instance_number, n.startup_time, s.old_hash_value, s.text_subset, s.address order by s.snap_id) p_cpu_time,
               s.user_io_wait_time, lag(s.user_io_wait_time) over (partition by s.dbid, s.instance_number, n.startup_time, s.old_hash_value, s.text_subset, s.address order by s.snap_id) p_user_io_wait_time,
               s.cluster_wait_time, lag(s.cluster_wait_time) over (partition by s.dbid, s.instance_number, n.startup_time, s.old_hash_value, s.text_subset, s.address order by s.snap_id) p_cluster_wait_time,
               s.application_wait_time, lag(s.application_wait_time) over (partition by s.dbid, s.instance_number, n.startup_time, s.old_hash_value, s.text_subset, s.address order by s.snap_id) p_application_wait_time,
               s.concurrency_wait_time, lag(s.concurrency_wait_time) over (partition by s.dbid, s.instance_number, n.startup_time, s.old_hash_value, s.text_subset, s.address order by s.snap_id) p_concurrency_wait_time,
               s.plsql_exec_time, lag(s.plsql_exec_time) over (partition by s.dbid, s.instance_number, n.startup_time, s.old_hash_value, s.text_subset, s.address order by s.snap_id) p_plsql_exec_time,
               s.buffer_gets, lag(s.buffer_gets) over (partition by s.dbid, s.instance_number, n.startup_time, s.old_hash_value, s.text_subset, s.address order by s.snap_id) p_buffer_gets,
               s.disk_reads, lag(s.disk_reads) over (partition by s.dbid, s.instance_number, n.startup_time, s.old_hash_value, s.text_subset, s.address order by s.snap_id) p_disk_reads,
               s.rows_processed, lag(s.rows_processed) over (partition by s.dbid, s.instance_number, n.startup_time, s.old_hash_value, s.text_subset, s.address order by s.snap_id) p_rows_processed,
               s.parse_calls, lag(s.parse_calls) over (partition by s.dbid, s.instance_number, n.startup_time, s.old_hash_value, s.text_subset, s.address order by s.snap_id) p_parse_calls,
               s.fetches, lag(s.fetches) over (partition by s.dbid, s.instance_number, n.startup_time, s.old_hash_value, s.text_subset, s.address order by s.snap_id) p_fetches,
               s.sorts, lag(s.sorts) over (partition by s.dbid, s.instance_number, n.startup_time, s.old_hash_value, s.text_subset, s.address order by s.snap_id) p_sorts,
               s.loads, lag(s.loads) over (partition by s.dbid, s.instance_number, n.startup_time, s.old_hash_value, s.text_subset, s.address order by s.snap_id) p_loads,
               s.invalidations, lag(s.invalidations) over (partition by s.dbid, s.instance_number, n.startup_time, s.old_hash_value, s.text_subset, s.address order by s.snap_id) p_invalidations,
               s.px_servers_executions, lag(s.px_servers_executions) over (partition by s.dbid, s.instance_number, n.startup_time, s.old_hash_value, s.text_subset, s.address order by s.snap_id) p_px_servers_executions
                from   perfstat.stats$sql_summary s, perfstat.stats$snapshot n
                where  s.dbid = &&dbtun_dbid
                and    s.snap_id between (select nvl(max(p.snap_id), &&dbtun_begin_snap) from perfstat.stats$snapshot p
                         where  p.dbid = &&dbtun_dbid and p.snap_id < &&dbtun_begin_snap)
                         and &&dbtun_end_snap
                and    n.snap_id = s.snap_id
                and    n.dbid = s.dbid
                and    n.instance_number = s.instance_number) x
        where  x.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap) d,
       (select pu.snap_id, pu.dbid, pu.instance_number, pu.old_hash_value, pu.text_subset,
               max(pu.plan_hash_value) keep (dense_rank last order by pu.last_active_time, pu.plan_hash_value) plan_hash_value,
               max(pu.cost) keep (dense_rank last order by pu.last_active_time, pu.plan_hash_value) cost
        from   perfstat.stats$sql_plan_usage pu
        where  pu.dbid = &&dbtun_dbid
        and    pu.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap
        group  by pu.snap_id, pu.dbid, pu.instance_number, pu.old_hash_value, pu.text_subset) u
where  (d.executions > nvl(d.p_executions, 0) or d.elapsed_time > nvl(d.p_elapsed_time, 0) or d.rst = 1)
and    u.snap_id (+) = d.snap_id
and    u.dbid (+) = d.dbid
and    u.instance_number (+) = d.instance_number
and    u.old_hash_value (+) = d.old_hash_value
and    u.text_subset (+) = d.text_subset
order  by d.snap_id, d.instance_number, d.sql_id
