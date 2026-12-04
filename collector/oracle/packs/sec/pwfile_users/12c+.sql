select w.username, w.sysdba, w.sysoper, w.sysasm, w.sysbackup, w.sysdg, w.syskm
from   v$pwfile_users w
order  by w.username
