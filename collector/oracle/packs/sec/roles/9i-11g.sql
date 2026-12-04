select r.role, null authentication_type, null oracle_maintained
from   dba_roles r
order  by r.role
