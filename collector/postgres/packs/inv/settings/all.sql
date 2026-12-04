select s.name,
       case when s.name like '%conninfo' or s.name like '%command' then null
            when s.source = 'session' then s.reset_val else s.setting end as setting,
       s.unit,
       s.vartype,
       case when s.source = 'session' then 'reset' else s.source end as source,
       case when s.name like '%conninfo' or s.name like '%command' then null else s.boot_val end as boot_val,
       s.pending_restart::text as pending_restart,
       case when s.name like '%command' and s.setting not in ('', '(disabled)')
            then coalesce(substring(s.setting from '(pgbackrest|wal-g|barman-cloud-wal-archive|barman-wal-archive|barman-wal-restore|pg_probackup|pg_receivewal|rsync|scp|gzip|pigz|lz4|zstd|aws|rclone|envdir|cp)'), 'other')
       end as tool,
       case when s.name like '%conninfo' or s.name like '%command' then (s.setting not in ('', '(disabled)'))::text end as is_set
from pg_settings s
order by s.name
