select distinct d.owner, d.name, d.type, d.referenced_name package
from   dba_dependencies d
where  d.referenced_owner in ('SYS', 'PUBLIC')
and    d.referenced_name in ('UTL_FILE', 'UTL_HTTP', 'UTL_TCP', 'UTL_SMTP', 'UTL_INADDR', 'UTL_MAIL', 'UTL_DBWS', 'UTL_ORAMTS', 'HTTPURITYPE', 'DBMS_LDAP', 'DBMS_SQL', 'DBMS_SYS_SQL', 'DBMS_JAVA', 'DBMS_JAVA_TEST', 'DBMS_BACKUP_RESTORE', 'DBMS_FILE_TRANSFER', 'DBMS_ADVISOR', 'DBMS_OBFUSCATION_TOOLKIT', 'DBMS_CRYPTO', 'DBMS_JOB', 'DBMS_SCHEDULER', 'DBMS_XMLGEN', 'DBMS_XMLQUERY', 'DBMS_LOB', 'DBMS_RANDOM', 'DBMS_AQADM_SYS', 'DBMS_REPCAT_SQL_UTL', 'DBMS_STREAMS_RPC', 'INITJVMAUX', 'DBMS_IJOB', 'DBMS_PRVTAQIM', 'DBMS_NETWORK_ACL_ADMIN')
and    d.owner not in ('SYS', 'PUBLIC')
order  by d.owner, d.name, d.referenced_name
