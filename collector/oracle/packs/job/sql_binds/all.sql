select b.sql_id, b.child_number, b.position, b.datatype_string, b.max_length, b.was_captured, b.last_captured
from   v$sql_bind_capture b
where  b.sql_id in (&&dbtun_sql_ids)
order  by b.sql_id, b.child_number, b.position
