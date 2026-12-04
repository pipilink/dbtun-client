-- dbtun sample: cursor attributes of SQL active during the sample (v$sql), one row per sql_id and plan.
-- define dbtun_sample_secs: length of the sample plus a margin. v$ only.
select 'A' || chr(31) || q.sql_id || chr(31) || to_char(q.plan_hash_value) || chr(31)
    || nvl2(q.parsing_schema_name, replace(replace(replace(replace(replace(substr(q.parsing_schema_name, 1, 30), '\', '\\'), chr(10), '\n'), chr(13), '\r'), chr(9), '\t'), chr(31), ' '), '\N') || chr(31)
    || nvl2(q.module, replace(replace(replace(replace(replace(substr(q.module, 1, 64), '\', '\\'), chr(10), '\n'), chr(13), '\r'), chr(9), '\t'), chr(31), ' '), '\N') || chr(31)
    || nvl2(q.sql_profile, replace(replace(replace(replace(replace(substr(q.sql_profile, 1, 64), '\', '\\'), chr(10), '\n'), chr(13), '\r'), chr(9), '\t'), chr(31), ' '), '\N') || chr(31)
    || nvl(to_char(q.optimizer_cost, 'TM9'), '\N') || chr(31) || nvl(to_char(q.program_id, 'TM9'), '\N') || chr(31) || nvl(to_char(q.program_line, 'TM9'), '\N')
from   (select s.sql_id, s.plan_hash_value, max(s.parsing_schema_name) parsing_schema_name,
               max(s.module) module, max(s.sql_profile) sql_profile, max(s.optimizer_cost) optimizer_cost,
               max(s.program_id) program_id, max(s.program_line#) program_line
        from   v$sql s
        where  s.last_active_time >= sysdate - &&dbtun_sample_secs / 86400
        group  by s.sql_id, s.plan_hash_value) q;
select '#dbtun-sample-end' from dual;
