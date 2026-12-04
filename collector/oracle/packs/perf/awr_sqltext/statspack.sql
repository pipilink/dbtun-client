select t.sql_id, t.command_type, t.piece + 1 piece, t.sql_text text
from   perfstat.stats$sqltext t,
       (select k.old_hash_value, k.text_subset
        from   (select s.old_hash_value, s.text_subset,
                       row_number() over (partition by s.sql_id order by s.old_hash_value, s.text_subset) rn
                from   (select distinct q.sql_id, q.old_hash_value, q.text_subset
                        from   perfstat.stats$sql_summary q
                        where  q.dbid = &&dbtun_dbid
                        and    q.snap_id between &&dbtun_begin_snap and &&dbtun_end_snap
                        and    q.sql_id is not null) s) k
        where  k.rn = 1) w
where  t.old_hash_value = w.old_hash_value
and    t.text_subset = w.text_subset
and    t.sql_id is not null
order  by t.sql_id, t.piece
