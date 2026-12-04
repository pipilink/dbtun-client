-- dbtun context: Postgres Pro edition (standard, enterprise...): only where pgpro_version() exists
select 'R' || chr(31) || 'pgpro_edition' || chr(31) || lower(pgpro_edition());
select '#dbtun-end';
