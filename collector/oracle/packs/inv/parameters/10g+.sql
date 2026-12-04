select p.name, p.value, p.isdefault, p.ismodified, p.isdeprecated, p.type
from   v$parameter p
order  by p.name
