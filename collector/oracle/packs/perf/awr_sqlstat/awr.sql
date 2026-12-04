select s.snap_id, s.instance_number, s.sql_id, s.plan_hash_value, s.force_matching_signature,
       s.parsing_schema_name, s.module, s.sql_profile, s.optimizer_cost, s.version_count, s.sharable_mem,
       s.executions_delta executions, s.elapsed_time_delta elapsed_us, s.cpu_time_delta cpu_us,
       s.iowait_delta iowait_us, s.clwait_delta clwait_us, s.apwait_delta apwait_us, s.ccwait_delta ccwait_us,
       s.plsexec_time_delta plsexec_us, s.buffer_gets_delta buffer_gets, s.disk_reads_delta disk_reads,
       s.rows_processed_delta rows_processed, s.parse_calls_delta parse_calls, s.fetches_delta fetches,
       s.sorts_delta sorts, s.loads_delta loads, s.invalidations_delta invalidations,
       s.px_servers_execs_delta px_execs, to_number(null) program_id, to_number(null) program_line
from   dba_hist_sqlstat s
where  s.dbid = &&dbtun_dbid
and    s.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap
order  by s.snap_id, s.instance_number, s.sql_id, s.plan_hash_value
