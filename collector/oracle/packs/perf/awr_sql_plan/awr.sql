select p.sql_id, p.plan_hash_value, p.id, p.parent_id, p.depth, p.position,
       p.operation, p.options, p.object_owner, p.object_name, p.object_type, p.optimizer,
       p.cost, p.cardinality, p.bytes, p.cpu_cost, p.io_cost,
       p.access_predicates, p.filter_predicates, p.timestamp plan_time
from   dba_hist_sql_plan p
where  p.dbid = &&dbtun_dbid
and    (p.sql_id, p.plan_hash_value) in (select s.sql_id, s.plan_hash_value from dba_hist_sqlstat s
                                         where  s.dbid = &&dbtun_dbid
                                         and    s.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap)
order  by p.sql_id, p.plan_hash_value, p.id
