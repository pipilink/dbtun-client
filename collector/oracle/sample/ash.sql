-- dbtun sample: active sessions now, in the column order of ora.perf.awr_ash (11.1+). define dbtun_sample_id.
-- Like ASH: ACTIVE sessions on CPU or in a non-idle wait; the sampling session itself is excluded. v$ only.
select 'H' || chr(31) || '&&dbtun_sample_id' || chr(31) || to_char(sysdate, 'YYYY-MM-DD"T"HH24:MI:SS') || chr(31) || sys_context('USERENV', 'INSTANCE') || chr(31)
    || to_char(s.sid) || chr(31) || to_char(s.serial#) || chr(31) || decode(s.type, 'BACKGROUND', 'BACKGROUND', 'FOREGROUND') || chr(31)
    || nvl(to_char(s.user#, 'TM9'), '\N') || chr(31) || nvl(s.sql_id, '\N') || chr(31) || nvl(to_char(s.sql_child_number, 'TM9'), '\N') || chr(31) || '\N' || chr(31)
    || '\N' || chr(31) || '\N' || chr(31) || nvl(to_char(s.plsql_entry_object_id, 'TM9'), '\N') || chr(31) || nvl(to_char(s.plsql_entry_subprogram_id, 'TM9'), '\N') || chr(31)
    || nvl(to_char(s.plsql_object_id, 'TM9'), '\N') || chr(31) || nvl(to_char(s.plsql_subprogram_id, 'TM9'), '\N') || chr(31)
    || decode(s.state, 'WAITING', s.event, '\N') || chr(31) || decode(s.state, 'WAITING', s.wait_class, '\N') || chr(31) || nvl(to_char(s.p1, 'TM9'), '\N') || chr(31)
    || nvl(to_char(s.p2, 'TM9'), '\N') || chr(31) || nvl(to_char(s.p3, 'TM9'), '\N') || chr(31) || decode(s.state, 'WAITING', 'WAITING', 'ON CPU') || chr(31) || '\N' || chr(31)
    || nvl(s.blocking_session_status, '\N') || chr(31) || nvl(to_char(s.blocking_session, 'TM9'), '\N') || chr(31) || '\N' || chr(31)
    || decode(s.row_wait_obj#, -1, '\N', to_char(s.row_wait_obj#)) || chr(31) || nvl(to_char(s.row_wait_file#, 'TM9'), '\N') || chr(31)
    || nvl(to_char(s.row_wait_block#, 'TM9'), '\N') || chr(31) || '\N' || chr(31) || '\N' || chr(31) || '\N' || chr(31) || '\N' || chr(31)
    || nvl2(s.program, replace(replace(replace(replace(replace(substr(s.program, 1, 64), '\', '\\'), chr(10), '\n'), chr(13), '\r'), chr(9), '\t'), chr(31), ' '), '\N') || chr(31)
    || nvl2(s.module, replace(replace(replace(replace(replace(substr(s.module, 1, 64), '\', '\\'), chr(10), '\n'), chr(13), '\r'), chr(9), '\t'), chr(31), ' '), '\N') || chr(31)
    || nvl2(s.machine, replace(replace(replace(replace(replace(substr(s.machine, 1, 64), '\', '\\'), chr(10), '\n'), chr(13), '\r'), chr(9), '\t'), chr(31), ' '), '\N')
from   v$session s
where  s.status = 'ACTIVE'
and    (s.state <> 'WAITING' or s.wait_class <> 'Idle')
and    s.sid <> to_number(sys_context('USERENV', 'SID'));
