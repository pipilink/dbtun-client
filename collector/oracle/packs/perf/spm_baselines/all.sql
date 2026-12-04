select b.sql_handle, b.plan_name, b.signature, b.origin, b.enabled, b.accepted, b.fixed, b.autopurge,
       b.created, b.last_modified, b.last_executed, b.parsing_schema_name, b.module, b.description,
       b.optimizer_cost, b.executions, b.elapsed_time, b.cpu_time, b.buffer_gets,
       dbms_lob.substr(b.sql_text, 600, 1) sql_text
from   dba_sql_plan_baselines b
order  by b.created
