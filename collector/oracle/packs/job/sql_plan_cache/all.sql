select p.sql_id, p.child_number, p.plan_hash_value, p.id, p.parent_id, p.depth, p.operation, p.options,
       p.object_owner, p.object_name, p.object_type, p.cost, p.cardinality, p.access_predicates, p.filter_predicates
from   v$sql_plan p,
       (select s.sql_id, s.plan_hash_value, max(s.child_number) child_number
        from   v$sql s
        where  s.sql_id in (&&dbtun_sql_ids)
        and    s.plan_hash_value > 0
        group  by s.sql_id, s.plan_hash_value) c
where  p.sql_id = c.sql_id
and    p.plan_hash_value = c.plan_hash_value
and    p.child_number = c.child_number
order  by p.sql_id, p.plan_hash_value, p.id
