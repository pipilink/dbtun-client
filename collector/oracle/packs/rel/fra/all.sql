select f.name, f.space_limit, f.space_used, f.space_reclaimable, f.number_of_files
from   v$recovery_file_dest f
