select o.owner, o.object_name table_name, c.column_name,
       h.savtime, h.timestamp# analyzetime, h.distcnt num_distinct, h.null_cnt num_nulls, h.density,
       h.avgcln avg_col_len, h.sample_size, nvl(g.endpoints, 0) endpoints
from   sys.wri$_optstat_histhead_history h, dba_objects o, dba_tab_cols c,
       (select gh.obj#, gh.intcol#, gh.savtime, count(*) endpoints
        from   sys.wri$_optstat_histgrm_history gh
        where  gh.savtime >= systimestamp - numtodsinterval(&&dbtun_window_days, 'DAY')
        group  by gh.obj#, gh.intcol#, gh.savtime) g
where  o.object_id = h.obj#
and    o.object_type = 'TABLE'
and    c.owner = o.owner
and    c.table_name = o.object_name
and    c.internal_column_id = h.intcol#
and    g.obj#(+) = h.obj#
and    g.intcol#(+) = h.intcol#
and    g.savtime(+) = h.savtime
and    h.savtime >= systimestamp - numtodsinterval(&&dbtun_window_days, 'DAY')
and    o.owner not in ('SYS', 'OUTLN', 'DBSNMP', 'SYSMAN', 'XDB', 'MDSYS', 'ORDSYS', 'ORDDATA', 'ORDPLUGINS', 'CTXSYS',
                     'EXFSYS', 'WMSYS', 'OLAPSYS', 'APPQOSSYS', 'OWBSYS', 'OWBSYS_AUDIT', 'FLOWS_FILES',
                     'ANONYMOUS', 'SI_INFORMTN_SCHEMA', 'MGMT_VIEW', 'DIP', 'ORACLE_OCM', 'XS$NULL',
                     'SPATIAL_CSW_ADMIN_USR', 'SPATIAL_WFS_ADMIN_USR', 'MDDATA', 'TSMSYS', 'PERFSTAT',
                     'APEX_PUBLIC_USER', 'APEX_030200', 'APEX_040000', 'APEX_040200', 'FLOWS_030000',
                     'AUDSYS', 'GSMADMIN_INTERNAL', 'LBACSYS', 'DVSYS', 'DVF', 'OJVMSYS', 'DBSFWUSER',
                     'REMOTE_SCHEDULER_AGENT', 'SYSBACKUP', 'SYSDG', 'SYSKM', 'SYSRAC', 'GGSYS',
                     'GSMCATUSER', 'GSMUSER', 'SYS$UMF', 'WKSYS', 'WKPROXY', 'WK_TEST')
order  by o.owner, o.object_name, c.column_name, h.savtime
