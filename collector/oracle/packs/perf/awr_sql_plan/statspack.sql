select u.sql_id, p.plan_hash_value, p.id, p.parent_id, p.depth, p.position,
       p.operation, p.options, p.object_owner, p.object_name, p.object_type, p.optimizer,
       p.cost, p.cardinality, p.bytes, p.cpu_cost, p.io_cost,
       p.access_predicates, p.filter_predicates, to_date(null) plan_time
from   perfstat.stats$sql_plan p,
       (select distinct x.sql_id, x.plan_hash_value
        from   perfstat.stats$sql_plan_usage x
        where  x.dbid = &&dbtun_dbid
        and    x.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap
        and    x.sql_id is not null) u
where  p.plan_hash_value = u.plan_hash_value
order  by u.sql_id, p.plan_hash_value, p.id
