select t.queryid,
       g.n as piece,
       substr(t.query, (g.n - 1) * 1000 + 1, 1000) as sql_text
from (
    select s.queryid::text as queryid,
           max(s.query) as query,
           row_number() over (order by sum(s.total_exec_time) desc) as rn
    from pg_stat_statements s
    where s.queryid is not null
    group by s.queryid
) t
cross join lateral generate_series(1, least(20, (length(t.query) + 999) / 1000)) as g(n)
where t.rn <= 2000
order by t.rn, g.n
