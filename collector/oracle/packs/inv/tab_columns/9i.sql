select c.owner, c.table_name, o.object_type, c.column_name, c.column_id,
       case when c.data_type_owner is null
              or c.data_type_owner in ('SYS', 'PUBLIC', 'MDSYS', 'XDB', 'ORDSYS', 'CTXSYS', 'WMSYS', 'OLAPSYS', 'EXFSYS')
            then c.data_type else 'USER-DEFINED' end data_type,
       c.data_length, c.data_precision, c.data_scale, c.char_length, c.char_used, c.nullable,
       c.num_distinct, c.num_nulls, c.density, c.num_buckets, null histogram, c.sample_size, c.avg_col_len,
       c.last_analyzed
from   dba_tab_columns c, dba_objects o
where  o.owner = c.owner
and    o.object_name = c.table_name
and    o.object_type in ('TABLE', 'VIEW', 'CLUSTER')
and    c.table_name not like 'BIN$%'
and    c.owner not in ('SYS', 'OUTLN', 'DBSNMP', 'SYSMAN', 'XDB', 'MDSYS', 'ORDSYS', 'ORDDATA', 'ORDPLUGINS', 'CTXSYS',
                     'EXFSYS', 'WMSYS', 'OLAPSYS', 'APPQOSSYS', 'OWBSYS', 'OWBSYS_AUDIT', 'FLOWS_FILES',
                     'ANONYMOUS', 'SI_INFORMTN_SCHEMA', 'MGMT_VIEW', 'DIP', 'ORACLE_OCM', 'XS$NULL',
                     'SPATIAL_CSW_ADMIN_USR', 'SPATIAL_WFS_ADMIN_USR', 'MDDATA', 'TSMSYS', 'PERFSTAT',
                     'APEX_PUBLIC_USER', 'APEX_030200', 'APEX_040000', 'APEX_040200', 'FLOWS_030000',
                     'AUDSYS', 'GSMADMIN_INTERNAL', 'LBACSYS', 'DVSYS', 'DVF', 'OJVMSYS', 'DBSFWUSER',
                     'REMOTE_SCHEDULER_AGENT', 'SYSBACKUP', 'SYSDG', 'SYSKM', 'SYSRAC', 'GGSYS',
                     'GSMCATUSER', 'GSMUSER', 'SYS$UMF', 'WKSYS', 'WKPROXY', 'WK_TEST')
order  by c.owner, c.table_name, c.column_id
