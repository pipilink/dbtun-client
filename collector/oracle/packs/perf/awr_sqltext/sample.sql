select t.sql_id, t.command_type, g.n piece,
       dbms_lob.substr(t.sql_fulltext, 600, (g.n - 1) * 600 + 1) text
from   (select s.sql_id, s.command_type, s.sql_fulltext,
               row_number() over (partition by s.sql_id order by s.child_number) rn
        from   v$sql s
        where  s.last_active_time >= to_date('&&dbtun_sample_begin', 'YYYY-MM-DD"T"HH24:MI:SS')) t,
       (select level n from dual connect by level <= 64) g
where  t.rn = 1
and    g.n <= ceil(dbms_lob.getlength(t.sql_fulltext) / 600)
order  by t.sql_id, g.n
