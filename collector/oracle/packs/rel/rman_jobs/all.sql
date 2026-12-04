select j.session_key, j.input_type, j.status, j.start_time, j.end_time, j.input_bytes, j.output_bytes,
       j.elapsed_seconds elapsed_s, j.output_device_type, j.autobackup_done
from   v$rman_backup_job_details j
where  j.start_time >= sysdate - greatest(&&dbtun_window_days, 14)
order  by j.start_time
