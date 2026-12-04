select a.rolname,
       case when a.rolpassword is null then 'none'
            when a.rolpassword like 'SCRAM-SHA-256$%' then 'scram'
            when a.rolpassword like 'md5________________________________' then 'md5'
            else 'plain' end as kind,
       case when a.rolpassword is null or a.rolpassword like 'SCRAM-SHA-256$%' then null
            else (exists (select 1
                          from (values (a.rolname::text), (a.rolname::text || '123'), ('postgres'), ('password'),
                                       ('123456'), ('12345678'), ('1234'), ('qwerty'), ('admin'), ('changeme'),
                                       ('secret'), ('111111'), ('test'), ('pass')) w(p)
                          where a.rolpassword in (w.p, 'md5' || md5(w.p || a.rolname::text))))::text
       end as weak
from pg_authid a
where a.rolcanlogin
order by a.rolname
