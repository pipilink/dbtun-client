select u.username, u.account_status, u.authentication_type, u.password_versions, u.oracle_maintained,
       cast(u.last_login as date) last_login, u.common, u.created
from   dba_users u
order  by u.username
