select j.client_name, j.window_name, j.job_name, j.job_status, j.job_start_time,
       extract(day from j.job_duration) * 86400 + extract(hour from j.job_duration) * 3600
       + extract(minute from j.job_duration) * 60 + extract(second from j.job_duration) duration_s,
       j.job_error, j.job_info
from   dba_autotask_job_history j
where  j.job_start_time >= systimestamp - numtodsinterval(&&dbtun_window_days, 'DAY')
order  by j.job_start_time
