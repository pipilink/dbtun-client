select s.queryid::text as queryid,
       d.datname,
       s.calls,
       s.plans,
       s.total_exec_time as total_exec_ms,
       s.mean_exec_time as mean_exec_ms,
       s.rows,
       s.shared_blks_hit,
       s.shared_blks_read,
       s.temp_blks_written
from pg_stat_statements s
left join pg_database d on d.oid = s.dbid
where s.queryid::text = any (string_to_array(:'dbtun_queryids', ','))
order by s.total_exec_time desc
