select r.role, r.authentication_type, r.oracle_maintained
from   dba_roles r
order  by r.role
