-- rollback: safe
-- Two kinds of service on one unit that fall due in the same week share one
-- block (#205): a unit goes to the workshop once, not twice. So a block may be
-- named by more than one row here, one per plan. The previous release writes one
-- row per block, which is still valid under the looser rule.
ALTER TABLE fleet_service_blocks DROP CONSTRAINT fleet_service_blocks_block_id_key;
ALTER TABLE fleet_service_blocks ADD CONSTRAINT fleet_service_blocks_block_plan_key UNIQUE (block_id, plan_id);
