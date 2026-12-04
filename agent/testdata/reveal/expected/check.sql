-- dbtun card c0ffee0001: pre-check for SHOP_APP.IX_DBTUN_74E54AF7
-- Target: Oracle 19.0.0.0.0 EE, DBID 1234567890
-- Read-only: changes nothing.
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
select num_rows, blocks, last_analyzed from dba_tables where owner = 'SHOP_APP' and table_name = 'ORDERS';
select i.index_name, listagg(c.column_name, ',') within group (order by c.column_position) cols, i.visibility
from   dba_indexes i, dba_ind_columns c
where  i.table_owner = 'SHOP_APP' and i.table_name = 'ORDERS'
and    c.index_owner = i.owner and c.index_name = i.index_name
group  by i.index_name, i.visibility order by 1;
select sql_id, executions, round(elapsed_time / 1e6) elapsed_s from v$sqlarea where sql_id in ('0abcdefgh1234');
prompt === Verdict: the guards of apply.sql checked now, nothing is changed ===
variable dbtun_v varchar2(2000)
variable dbtun_ix varchar2(9)
begin
  :dbtun_v := null;
  select max(visibility) into :dbtun_ix from dba_indexes where owner = 'SHOP_APP' and index_name = 'IX_DBTUN_74E54AF7';
end;
/
begin
  if :dbtun_v is null and :dbtun_ix is null then
    declare
      n number;
    begin
      select count(*) into n
      from   v$locked_object lo, dba_objects o, v$transaction t
      where  o.object_id = lo.object_id and o.owner = 'SHOP_APP' and o.object_name = 'ORDERS'
      and    t.xidusn = lo.xidusn and t.xidslot = lo.xidslot and t.xidsqn = lo.xidsqn
      and    (sysdate - t.start_date) * 86400 > 60;
      if n > 0 then
        raise_application_error(-20003, n || ' transaction(s) open > 60 s on ORDERS - retry later');
      end if;
    end;
  end if;
exception when others then
  if sqlcode between -20999 and -20000 then
    :dbtun_v := sqlerrm;
  else
    raise;
  end if;
end;
/
begin
  if :dbtun_v is null and :dbtun_ix is null then
    declare
      n number;
    begin
      select count(*) into n from v$sqlarea where sql_id in ('0abcdefgh1234');
      if n = 0 then
        raise_application_error(-20004, 'no required SQL in the cursor cache - index stays INVISIBLE, rerun later');
      end if;
    end;
  end if;
exception when others then
  if sqlcode between -20999 and -20000 then
    :dbtun_v := sqlerrm;
  else
    raise;
  end if;
end;
/
begin
  if :dbtun_v is null and :dbtun_ix = 'INVISIBLE' then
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
  end if;
exception when others then
  if sqlcode between -20999 and -20000 then
    :dbtun_v := sqlerrm;
  else
    raise;
  end if;
end;
/
declare
  v varchar2(2000) := :dbtun_v;
  h varchar2(2000);
begin
  if :dbtun_ix = 'VISIBLE' then
    h := 'index IX_DBTUN_74E54AF7 of this card exists and is VISIBLE: the card was applied before (apply.sql again changes nothing) - mark the card applied in dbtun (time of that apply.sql run)';
  elsif :dbtun_ix = 'INVISIBLE' and v is null then
    h := 'index IX_DBTUN_74E54AF7 exists INVISIBLE (an earlier apply.sql stopped on the plans): now they use it - apply.sql again makes it VISIBLE';
  elsif :dbtun_ix = 'INVISIBLE' then
    h := 'index IX_DBTUN_74E54AF7 exists INVISIBLE since an earlier apply.sql: it stays so until the plans use it; rollback.sql drops it';
  elsif v like 'ORA-20004:%' then
    h := 'apply.sql would build the index INVISIBLE and stop here: run it when the required SQL are in the cursor cache (under the usual load)';
  elsif :dbtun_ix is null and v is null then
    h := 'apply.sql compares the plans once the index is built: VISIBLE only if all the required SQL use it';
  end if;
  dbms_output.put_line(case when v is null then 'OK      the card can be applied' else 'STOP    ' || v end);
  if h is not null then
    dbms_output.put_line('HINT    ' || h);
  end if;
end;
/
