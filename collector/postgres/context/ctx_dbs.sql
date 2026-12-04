-- dbtun context: databases for checks of scope database (accept connections, not templates, CONNECT granted)
select 'D' || chr(31) || d.datname from pg_database d
where d.datallowconn and not d.datistemplate and has_database_privilege(d.datname, 'CONNECT')
  and d.datname !~ '[[:cntrl:]]'
order by d.datname;
select 'R' || chr(31) || 'db_total' || chr(31) || count(*)::text from pg_database d where not d.datistemplate;
select '#dbtun-end';
