select 'STMT' source, s.audit_option option_name, null policy_name, s.success, s.failure
from   dba_stmt_audit_opts s
where  s.user_name is null
and    s.proxy_name is null
union all
select 'PRIV', p.privilege, null, p.success, p.failure
from   dba_priv_audit_opts p
where  p.user_name is null
and    p.proxy_name is null
union all
select 'OPTION', o.parameter, null, o.value, null
from   v$option o
where  o.parameter = 'Unified Auditing'
union all
select 'POLICY', null, u.policy_name, u.success, u.failure
from   audit_unified_enabled_policies u
union all
select 'ACTION', a.audit_option, a.policy_name, null, null
from   audit_unified_policies a
where  a.audit_option in ('LOGON', 'ALL ACTIONS')
and    a.policy_name in (select e.policy_name from audit_unified_enabled_policies e)
