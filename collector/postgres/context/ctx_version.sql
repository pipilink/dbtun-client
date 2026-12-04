-- dbtun context: server version only (any PostgreSQL version: the collector refuses older than 9.6 by this line)
select 'R' || chr(31) || 'version_num' || chr(31) || current_setting('server_version_num');
select '#dbtun-end';
