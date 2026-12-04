select 'HISTORY' source, h.id patch_id, h.action, null status, cast(h.action_time as date) action_time,
       substr(h.comments, 1, 200) description, h.version
from   dba_registry_history h
union all
select 'SQLPATCH', p.patch_id, p.action, p.status, cast(p.action_time as date),
       substr(p.description, 1, 200), null
from   dba_registry_sqlpatch p
union all
select 'INSTANCE', null, null, null, null, null, i.version_full
from   v$instance i
