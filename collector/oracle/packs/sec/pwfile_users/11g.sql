select w.username, w.sysdba, w.sysoper, w.sysasm, null sysbackup, null sysdg, null syskm
from   v$pwfile_users w
order  by w.username
