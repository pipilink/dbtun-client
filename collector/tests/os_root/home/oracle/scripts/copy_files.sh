#!/bin/bash
# copy of the open database files (comment: alter database begin backup is not used)
tar czf /backup/oradata_$(date +%a).tgz /u01/oradata/ORCL
