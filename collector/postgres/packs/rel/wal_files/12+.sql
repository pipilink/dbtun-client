select w.files as wal_files,
       w.bytes as wal_bytes,
       r.files as ready_files,
       r.oldest_s as ready_oldest_s
from (select count(*) as files, sum(f.size) as bytes
      from pg_ls_waldir() f
      where f.name ~ '^[0-9A-F]{24}$') w,
     (select count(*) as files, extract(epoch from now() - min(s.modification))::bigint as oldest_s
      from pg_ls_archive_statusdir() s
      where s.name like '%.ready') r
