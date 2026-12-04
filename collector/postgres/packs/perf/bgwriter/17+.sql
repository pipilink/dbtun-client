select c.num_timed as checkpoints_timed,
       c.num_requested as checkpoints_req,
       c.write_time as checkpoint_write_ms,
       c.sync_time as checkpoint_sync_ms,
       c.buffers_written as buffers_checkpoint,
       b.buffers_clean,
       b.maxwritten_clean,
       null::bigint as buffers_backend,
       null::bigint as buffers_backend_fsync,
       b.buffers_alloc,
       b.stats_reset,
       c.stats_reset as checkpointer_reset
from pg_stat_bgwriter b
cross join pg_stat_checkpointer c
