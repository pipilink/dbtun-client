select t.snap_id, t.instance_number, t.name stat_name, t.value
from   perfstat.stats$sysstat t
where  t.dbid = &&dbtun_dbid
and    t.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap
and    t.name in ('redo size', 'redo entries', 'redo log space requests', 'redo synch time',
                       'user commits', 'user rollbacks', 'user calls', 'recursive calls', 'execute count',
                       'parse count (total)', 'parse count (hard)', 'parse count (failures)', 'parse time elapsed', 'session cursor cache hits',
                       'session logical reads', 'consistent gets', 'db block gets', 'db block changes',
                       'physical reads', 'physical writes', 'physical read total IO requests',
                       'physical write total IO requests', 'table scans (long tables)', 'table scans (short tables)',
                       'sorts (disk)', 'sorts (memory)', 'logons cumulative', 'CPU used by this session',
                       'bytes sent via SQL*Net to client', 'bytes received via SQL*Net from client',
                       'SQL*Net roundtrips to/from client')
order  by t.snap_id, t.instance_number, t.name
