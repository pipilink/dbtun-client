select l.owner, l.db_link, l.username, l.host, l.created
from   dba_db_links l
order  by l.owner, l.db_link
