select p.name, p.value, p.isdefault, p.ismodified, null isdeprecated, p.type
from   v$parameter p
order  by p.name
