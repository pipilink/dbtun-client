#!/bin/bash
rman target / cmdfile=/home/oracle/scripts/full.rcv
sqlplus -s system/manager@ORCL @/home/oracle/scripts/report.sql
