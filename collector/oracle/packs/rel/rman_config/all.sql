select c.name, c.value,
       case when upper(c.value) like '%SBT%' then
            case when lower(c.value) like '%openv%' or lower(c.value) like '%netbackup%'
                      or upper(c.value) like '%NB_ORA%' then 'netbackup'
                 when lower(c.value) like '%commvault%' or upper(c.value) like '%CVCLIENTNAME%'
                      or upper(c.value) like '%CVINSTANCENAME%' then 'commvault'
                 when lower(c.value) like '%tdpo%' or lower(c.value) like '%tivoli%' then 'tsm'
                 when lower(c.value) like '%/omni/%' or upper(c.value) like '%OB2%' then 'dataprotector'
                 when lower(c.value) like '%nsr%' then 'networker'
                 when lower(c.value) like '%veeam%' then 'veeam'
                 when lower(c.value) like '%avamar%' then 'avamar'
                 when lower(c.value) like '%rubackup%' then 'rubackup'
                 when lower(c.value) like '%/oracle/backup/%' or upper(c.value) like '%OB_MEDIA_FAMILY%'
                      or upper(c.value) like '%OB_DEVICE%' then 'osb'
                 when lower(c.value) like '%libosbws%' or lower(c.value) like '%libopc%' then 'cloud'
                 when lower(c.value) like '%libra.so%' or upper(c.value) like '%RA_WALLET%' then 'zdlra'
                 when lower(c.value) like '%disksbt%' then 'disksbt'
                 else 'other' end
       end sbt
from   v$rman_configuration c
order  by c.conf#
