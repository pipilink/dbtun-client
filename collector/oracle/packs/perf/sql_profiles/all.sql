select p.name, p.category, p.signature, p.type, p.status, p.force_matching, p.created, p.last_modified,
       dbms_lob.substr(p.sql_text, 600, 1) sql_text
from   dba_sql_profiles p
order  by p.created
