-- dbtun sample: cumulative v$ counters at one moment (11.1+). define dbtun_snap = 1 (begin) or 2 (end).
-- Lines: T time/instance, M time model, E system events, Y sysstat, O osstat, Q sqlstats. Read-only, v$ only.
select 'T' || chr(31) || '&&dbtun_snap' || chr(31) || to_char(sysdate, 'YYYY-MM-DD"T"HH24:MI:SS') || chr(31) || to_char(i.startup_time, 'YYYY-MM-DD"T"HH24:MI:SS') || chr(31)
    || to_char(i.instance_number) || chr(31) || i.instance_name || chr(31) || i.host_name || chr(31) || i.version || chr(31)
    || to_char(round((sysdate - date '1970-01-01') * 86400)) from v$instance i;
select 'M' || chr(31) || '&&dbtun_snap' || chr(31) || t.stat_name || chr(31) || to_char(t.value, 'TM9') from v$sys_time_model t;
select 'E' || chr(31) || '&&dbtun_snap' || chr(31) || e.event || chr(31) || e.wait_class || chr(31) || to_char(e.total_waits, 'TM9') || chr(31)
    || to_char(e.total_timeouts, 'TM9') || chr(31) || to_char(e.time_waited_micro, 'TM9') || chr(31) || nvl(to_char(e.total_waits_fg, 'TM9'), '\N') || chr(31)
    || nvl(to_char(e.time_waited_micro_fg, 'TM9'), '\N') from v$system_event e where e.wait_class <> 'Idle';
select 'Y' || chr(31) || '&&dbtun_snap' || chr(31) || s.name || chr(31)
    || to_char(s.value, 'TM9') from v$sysstat s where s.name in ('redo size', 'redo entries', 'redo log space requests', 'redo synch time',
    'user commits', 'user rollbacks', 'user calls', 'recursive calls', 'execute count', 'parse count (total)', 'parse count (hard)',
    'parse count (failures)', 'parse time elapsed', 'session cursor cache hits', 'session logical reads', 'consistent gets', 'db block gets', 'db block changes', 'physical reads',
    'physical writes', 'physical read total IO requests', 'physical write total IO requests', 'table scans (long tables)',
    'table scans (short tables)', 'sorts (disk)', 'sorts (memory)', 'logons cumulative', 'CPU used by this session',
    'bytes sent via SQL*Net to client', 'bytes received via SQL*Net from client', 'SQL*Net roundtrips to/from client');
select 'O' || chr(31) || '&&dbtun_snap' || chr(31) || o.stat_name || chr(31)
    || to_char(o.value, 'TM9') from v$osstat o where o.stat_name in ('NUM_CPUS', 'NUM_CPU_CORES', 'NUM_CPU_SOCKETS', 'PHYSICAL_MEMORY_BYTES',
    'BUSY_TIME', 'IDLE_TIME', 'IOWAIT_TIME', 'USER_TIME', 'SYS_TIME', 'LOAD', 'VM_IN_BYTES', 'VM_OUT_BYTES');
select 'Q' || chr(31) || '&&dbtun_snap' || chr(31) || q.sql_id || chr(31) || to_char(q.plan_hash_value) || chr(31)
    || nvl(to_char(q.force_matching_signature, 'TM9'), '\N') || chr(31) || to_char(q.executions, 'TM9') || chr(31) || to_char(q.elapsed_time, 'TM9') || chr(31)
    || to_char(q.cpu_time, 'TM9') || chr(31) || to_char(q.user_io_wait_time, 'TM9') || chr(31) || to_char(q.cluster_wait_time, 'TM9') || chr(31)
    || to_char(q.application_wait_time, 'TM9') || chr(31) || to_char(q.concurrency_wait_time, 'TM9') || chr(31) || to_char(q.plsql_exec_time, 'TM9') || chr(31)
    || to_char(q.buffer_gets, 'TM9') || chr(31) || to_char(q.disk_reads, 'TM9') || chr(31) || to_char(q.rows_processed, 'TM9') || chr(31)
    || to_char(q.parse_calls, 'TM9') || chr(31) || to_char(q.fetches, 'TM9') || chr(31) || to_char(q.sorts, 'TM9') || chr(31) || to_char(q.loads, 'TM9') || chr(31)
    || to_char(q.invalidations, 'TM9') || chr(31) || to_char(q.px_servers_executions, 'TM9') || chr(31) || to_char(q.version_count, 'TM9') || chr(31)
    || to_char(q.sharable_mem, 'TM9') from v$sqlstats q where q.executions > 0 or q.elapsed_time > 0;
select '#dbtun-snap-end' from dual;
