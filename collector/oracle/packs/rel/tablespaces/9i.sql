select t.tablespace_name, t.contents, t.status, 'NO' bigfile, f.files, f.autoext_files, f.alloc_bytes,
       f.max_bytes, nvl(fs.free_bytes, 0) free_bytes
from   dba_tablespaces t,
       (select a.tablespace_name, count(*) files, sum(decode(a.autoextensible, 'YES', 1, 0)) autoext_files,
               sum(a.bytes) alloc_bytes,
               sum(decode(a.autoextensible, 'YES', greatest(a.maxbytes, a.bytes), a.bytes)) max_bytes
        from   dba_data_files a
        group  by a.tablespace_name
        union all
        select b.tablespace_name, count(*), sum(decode(b.autoextensible, 'YES', 1, 0)), sum(b.bytes),
               sum(decode(b.autoextensible, 'YES', greatest(b.maxbytes, b.bytes), b.bytes))
        from   dba_temp_files b
        group  by b.tablespace_name) f,
       (select s.tablespace_name, sum(s.bytes) free_bytes
        from   dba_free_space s
        group  by s.tablespace_name) fs
where  f.tablespace_name = t.tablespace_name
and    fs.tablespace_name (+) = t.tablespace_name
order  by t.tablespace_name
