select u.file_type, u.percent_space_used pct_used, u.percent_space_reclaimable pct_reclaimable, u.number_of_files
from   v$flash_recovery_area_usage u
order  by u.percent_space_used desc
