select 'global' kind, to_char(null) owner, to_number(null) tables, upper(dbms_stats.get_prefs('PUBLISH')) value,
       to_date(null) last_analyzed
from   dual
union all
select 'publish_false', p.owner, count(*), 'FALSE', to_date(null)
from   dba_tab_stat_prefs p
where  p.preference_name = 'PUBLISH'
and    upper(p.preference_value) = 'FALSE'
group  by p.owner
union all
select 'pending', s.owner, count(distinct s.table_name), to_char(null), max(s.last_analyzed)
from   dba_tab_pending_stats s
where  s.partition_name is null
group  by s.owner
order  by 1, 2
