select d.dest_id, d.dest_name, d.status, d.target, d.destination, d.error, d.valid_now, d.transmit_mode,
       s.database_mode, s.recovery_mode, s.gap_status, s.archived_seq# archived_seq, s.applied_seq# applied_seq,
       nullif(s.db_unique_name, 'NONE') db_unique_name
from   v$archive_dest d, v$archive_dest_status s
where  s.dest_id = d.dest_id
and    d.status <> 'INACTIVE'
order  by d.dest_id
