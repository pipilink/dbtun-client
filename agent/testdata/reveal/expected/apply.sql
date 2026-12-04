-- dbtun card c0ffee0001: guarded index SHOP_APP.IX_DBTUN_74E54AF7 on ORDERS (CUSTOMER_ID, OrderDate)
-- Target: Oracle 19.0.0.0.0 EE, DBID 1234567890
-- CHANGES THE DATABASE: run only after the card is approved (approval is bound to the script hash).
-- Run as SYSDBA in the target database (PDB), output to a log:
--   sqlplus -s / as sysdba @script.sql > script.log </dev/null
set define off echo off verify off feedback on timing on
set serveroutput on size unlimited linesize 220 pagesize 200 trimspool on tab off
whenever sqlerror exit failure rollback
alter session set nls_date_format = 'YYYY-MM-DD HH24:MI:SS';
declare
  r v$database.database_role%type;
  d varchar2(40);
begin
  select database_role, to_char(dbid) into r, d from v$database;
  if d <> '1234567890' then
    raise_application_error(-20010, 'DBID ' || d || ', the card is for DBID 1234567890 - stop');
  end if;
  if r <> 'PRIMARY' then
    raise_application_error(-20001, 'database role is ' || r || ', expected PRIMARY - stop');
  end if;
  if sys_context('USERENV', 'CON_NAME') = 'CDB$ROOT' then
    raise_application_error(-20002, 'connected to CDB$ROOT - connect to the target PDB');
  end if;
end;
/
prompt === 1. Create the index INVISIBLE and gather its statistics ===
declare
  n  number;
  ts varchar2(128);
begin
  select count(*) into n from dba_indexes where owner = 'SHOP_APP' and index_name = 'IX_DBTUN_74E54AF7';
  if n > 0 then
    dbms_output.put_line('EXISTS  SHOP_APP.IX_DBTUN_74E54AF7 - not recreated');
  else
    select count(*) into n
    from   v$locked_object lo, dba_objects o, v$transaction t
    where  o.object_id = lo.object_id and o.owner = 'SHOP_APP' and o.object_name = 'ORDERS'
    and    t.xidusn = lo.xidusn and t.xidslot = lo.xidslot and t.xidsqn = lo.xidsqn
    and    (sysdate - t.start_date) * 86400 > 60;
    if n > 0 then
      raise_application_error(-20003, n || ' transaction(s) open > 60 s on ORDERS - retry later');
    end if;
    select max(tablespace_name) into ts from dba_tables where owner = 'SHOP_APP' and table_name = 'ORDERS';
    execute immediate 'create index "SHOP_APP"."IX_DBTUN_74E54AF7" on "SHOP_APP"."ORDERS" ("CUSTOMER_ID", "OrderDate")'
      || case when ts is not null then ' tablespace "' || ts || '"' end || ' online invisible';
    dbms_output.put_line('CREATED SHOP_APP.IX_DBTUN_74E54AF7 (invisible)');
  end if;
  dbms_stats.gather_index_stats('SHOP_APP', 'IX_DBTUN_74E54AF7', force => true);
end;
/
prompt === 2. Plans of the required SQL without (0) and with (1) the invisible index ===
declare
  type t_ids is table of varchar2(13);
  ids     t_ids := t_ids('0abcdefgh1234');
  txt     clob;
  sch     varchar2(128);
  uses    number;
  missing number := 0;
  fails   number := 0;
begin
  delete from sys.plan_table$ where statement_id like 'DBTUN\_%' escape '\';
  for i in 1 .. ids.count loop
    begin
      select sql_fulltext, parsing_schema_name into txt, sch from v$sqlarea where sql_id = ids(i) and rownum = 1;
    exception when no_data_found then
      dbms_output.put_line('MISSING ' || ids(i) || ': not in the cursor cache');
      missing := missing + 1;
      continue;
    end;
    for pass in 0 .. 1 loop
      execute immediate 'alter session set current_schema = "' || sch || '"';
      execute immediate 'alter session set optimizer_use_invisible_indexes = '
        || case pass when 0 then 'false' else 'true' end;
      execute immediate 'explain plan set statement_id = ''DBTUN_' || ids(i) || '_' || pass
        || ''' into sys.plan_table$ for ' || txt;
    end loop;
    execute immediate 'alter session set current_schema = SYS';
    execute immediate 'alter session set optimizer_use_invisible_indexes = false';
    select count(*) into uses from sys.plan_table$
    where  statement_id = 'DBTUN_' || ids(i) || '_1'
    and    object_owner = 'SHOP_APP' and object_name = 'IX_DBTUN_74E54AF7';
    dbms_output.put_line(ids(i) || ': ' || case when uses > 0 then 'USES IX_DBTUN_74E54AF7' else 'does NOT use IX_DBTUN_74E54AF7' end);
    if uses = 0 then fails := fails + 1; end if;
  end loop;
  if missing = ids.count then
    raise_application_error(-20004, 'no required SQL in the cursor cache - index stays INVISIBLE, rerun later');
  elsif fails > 0 then
    raise_application_error(-20005, fails || ' required SQL do not use IX_DBTUN_74E54AF7 - index stays INVISIBLE');
  end if;
end;
/
prompt === 3. All required SQL use the index: make it VISIBLE ===
alter index "SHOP_APP"."IX_DBTUN_74E54AF7" visible;
select index_name, visibility, status from dba_indexes where owner = 'SHOP_APP' and index_name = 'IX_DBTUN_74E54AF7';
