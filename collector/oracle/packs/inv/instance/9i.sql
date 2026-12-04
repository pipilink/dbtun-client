select i.instance_name, i.host_name, i.version, i.startup_time,
       d.dbid, d.name db_name, d.database_role, d.open_mode, d.log_mode,
       d.force_logging, null flashback_on, null cdb
from   v$instance i, v$database d
