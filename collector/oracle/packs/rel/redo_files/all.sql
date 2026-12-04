select 'REDO' kind, l.group# group_no, l.type file_type, l.member file_name, l.status
from   v$logfile l
union all
select 'CONTROL', null, null, c.name, c.status
from   v$controlfile c
order  by 1, 2, 4
