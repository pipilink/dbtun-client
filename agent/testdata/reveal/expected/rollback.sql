-- dbtun card c0ffee0001: rollback: drop SHOP_APP.IX_DBTUN_74E54AF7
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
declare
  n number;
begin
  select count(*) into n from dba_indexes where owner = 'SHOP_APP' and index_name = 'IX_DBTUN_74E54AF7';
  if n = 0 then
    dbms_output.put_line('ABSENT  SHOP_APP.IX_DBTUN_74E54AF7 - nothing to roll back');
  else
    execute immediate 'alter index "SHOP_APP"."IX_DBTUN_74E54AF7" invisible';
    execute immediate 'drop index "SHOP_APP"."IX_DBTUN_74E54AF7"';
    dbms_output.put_line('DROPPED SHOP_APP.IX_DBTUN_74E54AF7');
  end if;
end;
/
