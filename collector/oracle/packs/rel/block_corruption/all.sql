select c.file# file_no, c.block# block_no, c.blocks, c.corruption_change# change_no, c.corruption_type
from   v$database_block_corruption c
order  by c.file#, c.block#
