-- dbtun context: last reset of pg_stat_statements (extension 1.9+)
select 'R' || chr(31) || 'pgss_reset' || chr(31) || coalesce(to_char(i.stats_reset, 'YYYY-MM-DD"T"HH24:MI:SS'), '')
from pg_stat_statements_info i;
select '#dbtun-end';
