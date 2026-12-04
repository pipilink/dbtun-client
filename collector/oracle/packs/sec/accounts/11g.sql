select u.username, u.account_status, u.authentication_type, u.password_versions, null oracle_maintained,
       to_date(null) last_login, null common, u.created
from   dba_users u
order  by u.username
