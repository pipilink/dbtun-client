select p.profile, p.resource_name, p.limit limit_value
from   dba_profiles p
where  p.resource_type = 'PASSWORD'
order  by p.profile, p.resource_name
