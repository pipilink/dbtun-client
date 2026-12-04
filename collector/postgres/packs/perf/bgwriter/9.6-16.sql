select b.checkpoints_timed,
       b.checkpoints_req,
       b.checkpoint_write_time as checkpoint_write_ms,
       b.checkpoint_sync_time as checkpoint_sync_ms,
       b.buffers_checkpoint,
       b.buffers_clean,
       b.maxwritten_clean,
       b.buffers_backend,
       b.buffers_backend_fsync,
       b.buffers_alloc,
       b.stats_reset,
       null::timestamptz as checkpointer_reset
from pg_stat_bgwriter b
