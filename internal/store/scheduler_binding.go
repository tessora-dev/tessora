package store

import "context"

// On a dedicated cell verify the authenticated login and every workflow
// table before starting work. Never infer authorization from the GUCs.
func (db Store) CheckBinding(ctx context.Context, p Principal, login string) error {
	var ok bool
	err := db.Pool.QueryRow(ctx, `SELECT session_user::text=$1 AND current_user=session_user
 AND EXISTS (SELECT FROM wf_security.binding b JOIN pg_roles r ON b.login_oid=r.oid
 WHERE b.login=session_user AND r.rolname=session_user AND b.tenant=$2 AND b.ns=$3
 AND r.rolcanlogin AND NOT (r.rolsuper OR r.rolbypassrls OR r.rolcreaterole))
 AND NOT pg_has_role((SELECT relowner FROM pg_class WHERE oid='wf_security.binding'::regclass), 'MEMBER')
 AND NOT has_table_privilege('wf_security.binding','INSERT,UPDATE,DELETE,TRUNCATE')
 AND NOT has_table_privilege('wf_security.reference','INSERT,UPDATE,DELETE,TRUNCATE')
 AND EXISTS(SELECT FROM pg_trigger WHERE tgrelid='wf.history'::regclass AND tgname='protect_ledger' AND tgenabled IN ('O','A') AND tgfoid='wf.protect_ledger()'::regprocedure)
 AND NOT has_any_column_privilege('wf.history','UPDATE') AND NOT has_table_privilege('wf.history','DELETE,TRUNCATE')
 AND EXISTS(SELECT FROM pg_trigger WHERE tgrelid='wf.runs'::regclass AND tgname='guard_live' AND tgenabled IN ('O','A') AND tgfoid='wf.guard_live()'::regprocedure)
 AND EXISTS(SELECT FROM pg_trigger WHERE tgrelid='wf.runs'::regclass AND tgname='freeze_closed' AND tgenabled IN ('O','A') AND tgfoid=to_regprocedure('wf.freeze_closed()')) AND EXISTS(SELECT FROM pg_trigger WHERE tgrelid='wf.history'::regclass AND tgname='check_closed_append' AND tgenabled IN ('O','A') AND tgfoid=to_regprocedure('wf.check_closed_append()'))
 AND EXISTS(SELECT FROM pg_trigger WHERE tgrelid='wf.runs'::regclass AND tgname='stamp_layout' AND tgenabled IN ('O','A') AND tgfoid='wf.stamp_layout()'::regprocedure)
 AND EXISTS(SELECT FROM pg_trigger WHERE tgrelid='wf.history'::regclass AND tgname='invalidate_layout' AND tgenabled IN ('O','A') AND tgfoid='wf.invalidate_layout()'::regprocedure)
 AND has_table_privilege('wf.trigger_cursor','SELECT')
 AND NOT has_table_privilege('wf.trigger_cursor','DELETE,TRUNCATE')
 AND NOT EXISTS (SELECT FROM pg_attribute WHERE attrelid='wf.trigger_cursor'::regclass
 AND attnum>0 AND NOT attisdropped AND attname<>'next_at' AND has_column_privilege(attrelid,attnum,'UPDATE'))
 AND NOT EXISTS (SELECT FROM unnest(ARRAY['wf.upgrade_traffic','wf.traffic_start','wf.upgrade_log','wf.chain_position','wf.chain_batch','wf.flow_object','wf.flow_pin','wf.trigger_firing','wf.trigger_version','wf.trigger_decision','wf.trigger_consent','wf.trigger_budget','wf.trigger_capacity','wf.trigger_keys','wf.trigger_archive','wf.trigger_transition','wf.trigger_drain','wf.restore_check']) AS x(rel)
 WHERE to_regclass(rel) IS NULL OR NOT has_table_privilege(rel,'SELECT') OR NOT has_table_privilege(rel,'INSERT')
 OR has_any_column_privilege(rel,'UPDATE') OR has_table_privilege(rel,'DELETE,TRUNCATE'))
 AND to_regclass('wf.traffic_stop') IS NOT NULL AND to_regclass('wf.traffic_totals') IS NOT NULL AND to_regclass('wf.upgrade_due') IS NOT NULL AND to_regclass('wf.upgrade_takeover') IS NOT NULL
 AND to_regclass('wf.one_drain') IS NOT NULL
 AND NOT EXISTS (SELECT FROM unnest(ARRAY['wf.upgrade_job','wf.upgrade_item','wf.upgrade_auto']) rel
 WHERE NOT has_table_privilege(rel,'SELECT') OR NOT has_table_privilege(rel,'INSERT')
 OR has_table_privilege(rel,'DELETE,TRUNCATE'))
 AND NOT EXISTS (SELECT FROM pg_attribute
 WHERE attrelid IN ('wf.upgrade_job'::regclass,'wf.upgrade_item'::regclass,'wf.upgrade_auto'::regclass)
 AND attnum>0 AND NOT attisdropped AND has_column_privilege(attrelid,attnum,'UPDATE') IS DISTINCT FROM
 CASE WHEN attrelid='wf.upgrade_job'::regclass THEN attname='phase'
 WHEN attrelid='wf.upgrade_auto'::regclass THEN attname IN ('due_at','batches','moves','failures','reason')
 ELSE attname IN ('revision','successor','issues','result','checked_at','actor') END)
 AND has_table_privilege('wf.restore_target','SELECT')
 AND NOT has_column_privilege('wf.restore_target','target','INSERT')
 AND EXISTS(SELECT FROM pg_policy WHERE polrelid='wf.restore_target'::regclass AND polname='recovery_target' AND NOT polpermissive AND polcmd='a')
 AND NOT has_any_column_privilege('wf.restore_target','UPDATE')
 AND NOT has_table_privilege('wf.restore_target','DELETE,TRUNCATE')
 AND EXISTS(SELECT FROM pg_policy WHERE polrelid='wf.restore_check'::regclass AND polname='restore_identity' AND NOT polpermissive AND polcmd='a')
 AND has_table_privilege('wf.trigger_replica','SELECT') AND NOT has_table_privilege('wf.trigger_replica','DELETE,TRUNCATE')
 AND EXISTS(SELECT FROM pg_trigger WHERE tgrelid='wf.trigger_archive'::regclass AND tgname='archive_payload' AND tgenabled IN ('O','A') AND tgfoid='wf.cold_receipt()'::regprocedure)
 AND EXISTS(SELECT FROM pg_policy WHERE polrelid='wf.trigger_firing'::regclass AND polname='hot_receipt' AND NOT polpermissive AND polcmd='a')
 AND EXISTS(SELECT FROM pg_policy WHERE polrelid='wf.trigger_archive'::regclass AND polname='archive_closed' AND NOT polpermissive AND polcmd='a')
 AND has_table_privilege('wf.trigger_firing','SELECT')
 AND NOT has_table_privilege('wf.trigger_firing','UPDATE,DELETE,TRUNCATE')
 AND has_table_privilege('wf.pack_publisher','SELECT')
 AND NOT has_any_column_privilege('wf.pack_publisher','INSERT,UPDATE')
 AND NOT has_table_privilege('wf.pack_publisher','DELETE,TRUNCATE')
 AND EXISTS(SELECT FROM pg_trigger WHERE tgrelid='wf.pack_publisher'::regclass AND tgname='guard_publisher' AND tgenabled IN ('O','A'))
 AND EXISTS(SELECT FROM pg_trigger WHERE tgrelid='wf.pack_permit'::regclass AND tgname='require_build' AND tgenabled IN ('O','A'))
 AND has_table_privilege('wf.pack_permit','SELECT') AND has_column_privilege('wf.pack_permit','lock_marker','UPDATE')
 AND NOT has_any_column_privilege('wf.pack_permit','INSERT')
 AND NOT has_table_privilege('wf.pack_permit','DELETE,TRUNCATE')
 AND NOT EXISTS (SELECT FROM pg_attribute WHERE attrelid='wf.pack_permit'::regclass
 AND attnum>0 AND NOT attisdropped AND attname<>'lock_marker' AND has_column_privilege(attrelid,attnum,'UPDATE'))
 AND EXISTS(SELECT FROM pg_trigger WHERE tgrelid='wf.pack_permit'::regclass AND tgname='guard_permit' AND tgenabled IN ('O','A'))
 AND to_regclass('wf.effect_approval') IS NOT NULL AND to_regclass('wf.effect_series') IS NOT NULL AND to_regclass('wf.effect_event') IS NOT NULL
 AND to_regclass('wf.effect_attestation') IS NOT NULL AND to_regclass('wf.workflow_referral') IS NOT NULL
 AND NOT has_any_column_privilege('wf.effect_approval','INSERT')
 AND (SELECT count(*)=2 FROM pg_attribute WHERE attrelid=to_regclass('wf.effect_approval') AND attname IN ('authorized_by','authorized_at') AND NOT attisdropped)
 AND NOT has_table_privilege('wf.effect_approval','DELETE,TRUNCATE')
 AND NOT EXISTS (SELECT FROM pg_attribute WHERE attrelid=to_regclass('wf.effect_approval')
 AND attnum>0 AND NOT attisdropped AND attname<>'lock_marker'
 AND has_column_privilege(attrelid,attnum,'UPDATE'))
 AND EXISTS (SELECT FROM pg_policy WHERE polrelid='wf.reconciliation_record'::regclass AND polname='permanent_revocation' AND NOT polpermissive AND polcmd='w')
 AND (SELECT count(*) FROM pg_index WHERE indrelid='wf.effect_event'::regclass AND indisvalid AND indisunique
 AND indexrelid IN (to_regclass('wf.one_effect_send'),to_regclass('wf.one_effect_fact'),to_regclass('wf.one_effect_ticket')))=3
 AND to_regclass('wf.incident_policy') IS NOT NULL AND to_regclass('wf.reconciliation_record') IS NOT NULL
 AND EXISTS (SELECT FROM pg_policy WHERE polrelid='wf.history'::regclass AND polname='reviewed_waiver' AND NOT polpermissive AND polcmd='a')
 AND EXISTS (SELECT FROM pg_policy WHERE polrelid='wf.history'::regclass AND polname='reviewed_close' AND NOT polpermissive AND polcmd='a')
 AND to_regclass('wf.sweep_retention') IS NOT NULL AND has_table_privilege('wf.sweep_retry','DELETE')
 AND EXISTS (SELECT FROM pg_policy WHERE polrelid='wf.sweep_retry'::regclass
  AND polname='obsolete_only' AND polcmd='d' AND NOT polpermissive)
 AND NOT EXISTS (SELECT FROM pg_class c WHERE c.relnamespace='wf'::regnamespace
 AND c.relkind IN ('r','p') AND (NOT c.relrowsecurity OR NOT c.relforcerowsecurity
 OR pg_has_role(c.relowner,'MEMBER')
 OR NOT EXISTS (SELECT FROM pg_policy p WHERE p.polrelid=c.oid
 AND p.polname='login_scope' AND NOT p.polpermissive AND p.polcmd='*' AND 0=ANY(p.polroles)
 AND p.polwithcheck IS NULL AND pg_get_expr(p.polqual,c.oid)=(SELECT guard FROM wf_security.reference))))`,
		login, p.Tenant, p.Namespace).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrDenied
	}
	return nil
}
