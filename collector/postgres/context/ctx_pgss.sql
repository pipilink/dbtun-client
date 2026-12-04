-- dbtun context: pg_stat_statements is created here and its library is loaded (shared_preload_libraries)
select 'R' || chr(31) || 'pgss_rows' || chr(31) || count(*)::text from pg_stat_statements(false);
select '#dbtun-end';
