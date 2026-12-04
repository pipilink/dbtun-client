select count(*) fixed_tables, count(s.last_analyzed) analyzed
from   dba_tab_statistics s
where  s.object_type = 'FIXED TABLE'
