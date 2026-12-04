select e.code, count(*) occurrences, min(e.t) first_time, max(e.t) last_time,
       max(e.msg) keep (dense_rank last order by e.t) sample
from   (select nvl2(x.r, 'ORA-' || lpad(substr(x.r, 5), 5, '0'), null) code, x.t, x.msg
        from   (select regexp_substr(a.message_text, 'ORA-[0-9]+') r, cast(a.originating_timestamp as date) t,
                       substr(a.message_text, 1, 300) msg
                from   v$diag_alert_ext a
                where  a.originating_timestamp >= systimestamp - numtodsinterval(&&dbtun_window_days, 'DAY')
                and    a.message_text like '%ORA-%') x) e
where  e.code is not null
group  by e.code
order  by count(*) desc
