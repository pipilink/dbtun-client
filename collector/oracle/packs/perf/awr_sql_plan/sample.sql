select p.sql_id, p.plan_hash_value, p.id, p.parent_id, p.depth, p.position,
       p.operation, p.options, p.object_owner, p.object_name, p.object_type, p.optimizer,
       p.cost, p.cardinality, p.bytes, p.cpu_cost, p.io_cost,
       p.access_predicates, p.filter_predicates, p.timestamp plan_time
from   v$sql_plan p,
       (select s.sql_id, s.plan_hash_value, min(s.child_number) child_number
        from   v$sql s
        where  s.last_active_time >= to_date('&&dbtun_sample_begin', 'YYYY-MM-DD"T"HH24:MI:SS')
        and    s.plan_hash_value > 0
        group  by s.sql_id, s.plan_hash_value) c
where  p.sql_id = c.sql_id
and    p.plan_hash_value = c.plan_hash_value
and    p.child_number = c.child_number
order  by p.sql_id, p.plan_hash_value, p.id
