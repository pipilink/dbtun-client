select s.sql_id, s.child_number, s.plan_hash_value, s.parsing_schema_name, s.executions,
       s.elapsed_time elapsed_us, s.cpu_time cpu_us, s.buffer_gets, s.rows_processed, s.loads, s.invalidations,
       cast(null as varchar2(1)) is_bind_sensitive, cast(null as varchar2(1)) is_bind_aware,
       cast(null as varchar2(1)) is_shareable, s.is_obsolete,
       cast(null as varchar2(1)) baseline, nvl2(s.sql_profile, 'Y', 'N') profile, cast(null as varchar2(1)) patch,
       s.optimizer_env_hash_value optimizer_env_hash,
       to_date(s.first_load_time, 'YYYY-MM-DD/HH24:MI:SS') first_load_time, s.last_active_time,
       (select max(case when instr(p.other_xml, 'type="cardinality_feedback"') > 0 then 'Y' else 'N' end)
        from   v$sql_plan p
        where  p.sql_id = s.sql_id and p.child_address = s.child_address and p.other_xml is not null) cf_note,
       (select max(case when instr(p.other_xml, 'type="dynamic_sampling"') > 0 then 'Y' else 'N' end)
        from   v$sql_plan p
        where  p.sql_id = s.sql_id and p.child_address = s.child_address and p.other_xml is not null) ds_note,
       cast(null as varchar2(1)) adaptive_note
from   v$sql s
where  s.sql_id in (&&dbtun_sql_ids)
order  by s.sql_id, s.child_number
