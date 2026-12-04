select d.datname,
       pg_get_userbyid(d.datdba) as owner,
       pg_encoding_to_char(d.encoding) as encoding,
       d.datcollate,
       d.datctype,
       case when has_database_privilege(d.oid, 'CONNECT') then pg_database_size(d.oid) end as size_bytes,
       d.datallowconn::text as allow_conn,
       d.datistemplate::text as is_template,
       d.datconnlimit as conn_limit,
       age(d.datfrozenxid) as frozen_xid_age,
       mxid_age(d.datminmxid) as min_mxid_age,
       t.spcname as tablespace
from pg_database d
left join pg_tablespace t on t.oid = d.dattablespace
order by d.datname
