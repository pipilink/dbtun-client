select o.owner, o.object_name index_name, o.subobject_name partition_name, o.object_type,
       h.savtime, h.analyzetime, h.rowcnt num_rows, h.blevel, h.leafcnt leaf_blocks, h.distkey distinct_keys,
       h.clufac clustering_factor, h.samplesize sample_size
from   sys.wri$_optstat_ind_history h, dba_objects o
where  o.object_id = h.obj#
and    o.object_type in ('INDEX', 'INDEX PARTITION', 'INDEX SUBPARTITION')
and    h.savtime >= systimestamp - numtodsinterval(&&dbtun_window_days, 'DAY')
and    o.owner not in ('SYS', 'OUTLN', 'DBSNMP', 'SYSMAN', 'XDB', 'MDSYS', 'ORDSYS', 'ORDDATA', 'ORDPLUGINS', 'CTXSYS',
                     'EXFSYS', 'WMSYS', 'OLAPSYS', 'APPQOSSYS', 'OWBSYS', 'OWBSYS_AUDIT', 'FLOWS_FILES',
                     'ANONYMOUS', 'SI_INFORMTN_SCHEMA', 'MGMT_VIEW', 'DIP', 'ORACLE_OCM', 'XS$NULL',
                     'SPATIAL_CSW_ADMIN_USR', 'SPATIAL_WFS_ADMIN_USR', 'MDDATA', 'TSMSYS', 'PERFSTAT',
                     'APEX_PUBLIC_USER', 'APEX_030200', 'APEX_040000', 'APEX_040200', 'FLOWS_030000',
                     'AUDSYS', 'GSMADMIN_INTERNAL', 'LBACSYS', 'DVSYS', 'DVF', 'OJVMSYS', 'DBSFWUSER',
                     'REMOTE_SCHEDULER_AGENT', 'SYSBACKUP', 'SYSDG', 'SYSKM', 'SYSRAC', 'GGSYS',
                     'GSMCATUSER', 'GSMUSER', 'SYS$UMF', 'WKSYS', 'WKPROXY', 'WK_TEST')
order  by o.owner, o.object_name, o.subobject_name, h.savtime
