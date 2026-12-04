-- dbtun context: Data Pump directory for OS checks (open database). Lines "P<US>role<US>dir".
select 'P' || chr(31) || 'dump' || chr(31) || directory_path from dba_directories where directory_name = 'DATA_PUMP_DIR';
select '#dbtun-end' from dual;
