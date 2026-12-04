select * from (
  select q.force_matching_signature, max(q.parsing_schema_name) parsing_schema_name, max(q.module) module,
         count(*) cursors, sum(q.executions) executions, sum(q.parse_calls) parse_calls,
         sum(q.sharable_mem) sharable_mem, min(q.sql_id) sql_id_example, max(q.last_active_time) last_active
  from   v$sqlarea q
  where  q.force_matching_signature <> 0
  and    q.force_matching_signature <> q.exact_matching_signature
  group  by q.force_matching_signature
  having count(*) >= 10
  order  by count(*) desc
)
where  rownum <= 200
