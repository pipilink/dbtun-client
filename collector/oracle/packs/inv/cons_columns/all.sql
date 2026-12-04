select cc.owner, cc.constraint_name, cc.table_name, cc.column_name, cc.position
from   dba_cons_columns cc, dba_constraints c
where  c.owner = cc.owner
and    c.constraint_name = cc.constraint_name
and    c.constraint_type in ('P', 'U', 'R')
and    cc.owner not in ('SYS', 'OUTLN', 'DBSNMP', 'SYSMAN', 'XDB', 'MDSYS', 'ORDSYS', 'ORDDATA', 'ORDPLUGINS', 'CTXSYS',
                     'EXFSYS', 'WMSYS', 'OLAPSYS', 'APPQOSSYS', 'OWBSYS', 'OWBSYS_AUDIT', 'FLOWS_FILES',
                     'ANONYMOUS', 'SI_INFORMTN_SCHEMA', 'MGMT_VIEW', 'DIP', 'ORACLE_OCM', 'XS$NULL',
                     'SPATIAL_CSW_ADMIN_USR', 'SPATIAL_WFS_ADMIN_USR', 'MDDATA', 'TSMSYS', 'PERFSTAT',
                     'APEX_PUBLIC_USER', 'APEX_030200', 'APEX_040000', 'APEX_040200', 'FLOWS_030000',
                     'AUDSYS', 'GSMADMIN_INTERNAL', 'LBACSYS', 'DVSYS', 'DVF', 'OJVMSYS', 'DBSFWUSER',
                     'REMOTE_SCHEDULER_AGENT', 'SYSBACKUP', 'SYSDG', 'SYSKM', 'SYSRAC', 'GGSYS',
                     'GSMCATUSER', 'GSMUSER', 'SYS$UMF', 'WKSYS', 'WKPROXY', 'WK_TEST')
order  by cc.owner, cc.constraint_name, cc.position
