select 'STMT' source, s.audit_option option_name, null policy_name, s.success, s.failure
from   dba_stmt_audit_opts s
where  s.user_name is null
and    s.proxy_name is null
union all
select 'PRIV', p.privilege, null, p.success, p.failure
from   dba_priv_audit_opts p
where  p.user_name is null
and    p.proxy_name is null
