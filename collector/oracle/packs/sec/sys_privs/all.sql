select p.grantee, decode(u.username, null, 'ROLE', 'USER') grantee_type, p.privilege, p.admin_option
from   dba_sys_privs p, dba_users u
where  u.username (+) = p.grantee
and    (p.privilege like '% ANY %' or p.privilege like '% ANY' or p.privilege in ('ALTER SYSTEM', 'ALTER DATABASE', 'ALTER USER', 'CREATE USER', 'DROP USER', 'BECOME USER', 'GRANT ANY ROLE', 'GRANT ANY PRIVILEGE', 'GRANT ANY OBJECT PRIVILEGE', 'CREATE PUBLIC DATABASE LINK', 'CREATE PUBLIC SYNONYM', 'DROP PUBLIC SYNONYM', 'EXEMPT ACCESS POLICY', 'EXEMPT REDACTION POLICY', 'AUDIT SYSTEM', 'AUDIT ANY', 'ADMINISTER DATABASE TRIGGER', 'CREATE EXTERNAL JOB', 'CREATE LIBRARY', 'ALTER PROFILE', 'DROP PROFILE', 'ADMINISTER KEY MANAGEMENT', 'LOGMINING', 'SYSDBA', 'SYSOPER'))
order  by p.privilege, p.grantee
