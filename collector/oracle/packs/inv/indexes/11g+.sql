select i.owner, i.index_name, i.index_type, i.table_owner, i.table_name, i.uniqueness, i.status,
       i.visibility visibility, i.partitioned, i.blevel, i.leaf_blocks, i.distinct_keys, i.clustering_factor,
       i.num_rows, i.last_analyzed, i.degree, i.tablespace_name
from   dba_indexes i
where  i.owner not in ('SYS', 'OUTLN', 'DBSNMP', 'SYSMAN', 'XDB', 'MDSYS', 'ORDSYS', 'ORDDATA', 'ORDPLUGINS', 'CTXSYS',
                     'EXFSYS', 'WMSYS', 'OLAPSYS', 'APPQOSSYS', 'OWBSYS', 'OWBSYS_AUDIT', 'FLOWS_FILES',
                     'ANONYMOUS', 'SI_INFORMTN_SCHEMA', 'MGMT_VIEW', 'DIP', 'ORACLE_OCM', 'XS$NULL',
                     'SPATIAL_CSW_ADMIN_USR', 'SPATIAL_WFS_ADMIN_USR', 'MDDATA', 'TSMSYS', 'PERFSTAT',
                     'APEX_PUBLIC_USER', 'APEX_030200', 'APEX_040000', 'APEX_040200', 'FLOWS_030000',
                     'AUDSYS', 'GSMADMIN_INTERNAL', 'LBACSYS', 'DVSYS', 'DVF', 'OJVMSYS', 'DBSFWUSER',
                     'REMOTE_SCHEDULER_AGENT', 'SYSBACKUP', 'SYSDG', 'SYSKM', 'SYSRAC', 'GGSYS',
                     'GSMCATUSER', 'GSMUSER', 'SYS$UMF', 'WKSYS', 'WKPROXY', 'WK_TEST')
order  by i.table_owner, i.table_name, i.index_name
