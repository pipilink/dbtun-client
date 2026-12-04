select w.files as wal_files,
       w.bytes as wal_bytes,
       null::bigint as ready_files,
       null::bigint as ready_oldest_s
from (select count(*) as files, sum(f.size) as bytes
      from pg_ls_waldir() f
      where f.name ~ '^[0-9A-F]{24}$') w
