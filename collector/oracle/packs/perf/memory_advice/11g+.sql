select 'db_cache' advisor, a.name name, a.size_for_estimate * 1048576 size_bytes, a.size_factor size_factor,
       to_number(null) estd_db_time_s, a.estd_physical_reads estd_phys_reads,
       a.estd_physical_read_time estd_read_time_s, a.estd_pct_of_db_time_for_reads estd_pct_db_time_reads,
       to_number(null) estd_extra_bytes_rw, to_number(null) estd_overalloc, to_number(null) estd_lc_time_saved_s,
       to_number(null) estd_lc_load_time_s, to_number(null) value
from   v$db_cache_advice a
where  a.advice_status = 'ON'
and    a.name = 'DEFAULT'
and    a.block_size = (select to_number(p.value) from v$parameter p where p.name = 'db_block_size')
union all
select 'sga_target', null, s.sga_size * 1048576, s.sga_size_factor, s.estd_db_time, s.estd_physical_reads,
       null, null, null, null, null, null, null
from   v$sga_target_advice s
union all
select 'memory_target', null, m.memory_size * 1048576, m.memory_size_factor, m.estd_db_time, null,
       null, null, null, null, null, null, null
from   v$memory_target_advice m
union all
select 'pga_target', null, g.pga_target_for_estimate, g.pga_target_factor, null, null,
       null, null, g.estd_extra_bytes_rw, g.estd_overalloc_count, null, null, g.estd_pga_cache_hit_percentage
from   v$pga_target_advice g
where  g.advice_status = 'ON'
union all
select 'shared_pool', null, sp.shared_pool_size_for_estimate * 1048576, sp.shared_pool_size_factor, null, null,
       null, null, null, null, sp.estd_lc_time_saved, sp.estd_lc_load_time, null
from   v$shared_pool_advice sp
union all
select 'sgainfo', i.name, null, null, null, null, null, null, null, null, null, null, i.bytes
from   v$sgainfo i
union all
select 'pgastat', ps.name, null, null, null, null, null, null, null, null, null, null, ps.value
from   v$pgastat ps
where  ps.name in ('aggregate PGA target parameter', 'total PGA allocated', 'maximum PGA allocated',
                   'over allocation count', 'cache hit percentage', 'extra bytes read/written', 'bytes processed')
order  by 1, 2, 3
