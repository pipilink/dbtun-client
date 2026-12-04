select w.username, w.sysdba, w.sysoper, null sysasm, null sysbackup, null sysdg, null syskm
from   v$pwfile_users w
order  by w.username
