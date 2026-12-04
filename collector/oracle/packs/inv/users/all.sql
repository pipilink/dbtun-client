select u.username, u.user_id, u.account_status, u.default_tablespace, u.temporary_tablespace,
       u.profile, u.created, u.lock_date, u.expiry_date
from   dba_users u
order  by u.user_id
