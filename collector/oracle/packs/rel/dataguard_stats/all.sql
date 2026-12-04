select g.name, g.value, g.unit, g.time_computed,
       case when g.name like '%lag' and g.value like '+%'
            then extract(day from to_dsinterval(g.value)) * 86400 + extract(hour from to_dsinterval(g.value)) * 3600
                 + extract(minute from to_dsinterval(g.value)) * 60 + extract(second from to_dsinterval(g.value))
       end lag_s
from   v$dataguard_stats g
order  by g.name
