select 'HISTORY' source, h.id patch_id, h.action, null status, cast(h.action_time as date) action_time,
       substr(h.comments, 1, 200) description, h.version
from   dba_registry_history h
