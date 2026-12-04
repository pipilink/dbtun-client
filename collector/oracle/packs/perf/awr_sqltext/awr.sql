select t.sql_id, t.command_type, g.n piece,
       dbms_lob.substr(t.sql_text, 600, (g.n - 1) * 600 + 1) text
from   dba_hist_sqltext t,
       (select level n from dual connect by level <= 64) g
where  t.dbid = &&dbtun_dbid
and    g.n <= ceil(dbms_lob.getlength(t.sql_text) / 600)
and    t.sql_id in (select s.sql_id from dba_hist_sqlstat s
                    where  s.dbid = &&dbtun_dbid
                    and    s.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap
                    union
                    select a.sql_id from dba_hist_active_sess_history a
                    where  a.dbid = &&dbtun_dbid
                    and    a.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap
                    and    a.sql_id is not null
                    union
                    select a.top_level_sql_id from dba_hist_active_sess_history a
                    where  a.dbid = &&dbtun_dbid
                    and    a.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap
                    and    a.top_level_sql_id is not null)
order  by t.sql_id, g.n
