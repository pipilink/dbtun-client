select r.grantee, decode(u.username, null, 'ROLE', 'USER') grantee_type, r.granted_role, r.admin_option,
       r.default_role
from   dba_role_privs r, dba_users u
where  u.username (+) = r.grantee
and    (r.granted_role in ('DBA', 'IMP_FULL_DATABASE', 'EXP_FULL_DATABASE', 'DATAPUMP_IMP_FULL_DATABASE', 'DATAPUMP_EXP_FULL_DATABASE', 'SELECT_CATALOG_ROLE', 'EXECUTE_CATALOG_ROLE', 'DELETE_CATALOG_ROLE', 'SCHEDULER_ADMIN', 'AQ_ADMINISTRATOR_ROLE', 'CDB_DBA', 'PDB_DBA', 'AUDIT_ADMIN', 'RECOVERY_CATALOG_OWNER') or r.admin_option = 'YES')
order  by r.granted_role, r.grantee
