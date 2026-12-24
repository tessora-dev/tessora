package m2

import (
	"context"
	"strings"

	"example.com/tessora/internal/verify"
	migration "example.com/tessora/migrations/m2"
	"github.com/jackc/pgx/v5"
)

// Install creates an empty-database profile including the mandatory local revision.
func Install(ctx context.Context, c *pgx.Conn, root string) error {
	return install(ctx, c, root, false)
}

// Upgrade adds revision 001 to a verified 060 installation, once.
func Upgrade(ctx context.Context, c *pgx.Conn, root string) error {
	return migrate(ctx, c, root, false)
}

// Withdraw requires an offline database. Keep it offline until Upgrade succeeds.
func Withdraw(ctx context.Context, c *pgx.Conn, root string) error {
	return migrate(ctx, c, root, true)
}

func migrate(ctx context.Context, c *pgx.Conn, root string, down bool) error {
	if _, err := verify.ProfileFiles(root); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, c, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "set local search_path=pg_catalog,pg_temp; set local lock_timeout='5s'"); err != nil {
			return err
		}
		if down {
			if err := requireF7(ctx, tx); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, migration.Down)
			return err
		}
		return applyF7(ctx, tx)
	})
}

func applyF7(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, migration.Up); err != nil {
		return err
	}
	return requireF7(ctx, tx)
}

// Compare bodies with the embedded source, including when the version label
// survives CREATE OR REPLACE. No service role needs EXECUTE on either function.
func requireF7(ctx context.Context, tx pgx.Tx) error {
	var ready bool
	body := func(tag string) string {
		_, tail, _ := strings.Cut(migration.Up, "AS "+tag)
		src, _, _ := strings.Cut(tail, tag+";")
		return src
	}
	err := tx.QueryRow(ctx, `select count(*)=3 and bool_and(
 t.tgenabled='O' and t.tgtype=v.kind and t.tgdeferrable=v.deferred and t.tginitdeferred=v.deferred
 and (case when v.tbl='postings' then
      position('WHEN ((new.phase = ''settle''::text))' in pg_get_triggerdef(t.oid))>0
    else t.tgqual is null end)
 and p.proowner=d.datdba and not p.prosecdef
 and not has_function_privilege('public',p.oid,'execute')
 and not exists (select from pg_roles r where (left(r.rolname,3)='m2_' or left(r.rolname,4)='svc_')
   and has_function_privilege(r.oid,p.oid,'execute'))
 and p.proconfig is not null and p.proconfig @> array['search_path=pg_catalog, pg_temp','row_security=on']
 and p.prosrc=v.src and c.relrowsecurity and c.relforcerowsecurity
 and (v.deferred or obj_description(p.oid,'pg_proc') is not distinct from 'M2/060+001'))
 and (select count(*)=3 and bool_and(relrowsecurity and relforcerowsecurity
   and (select count(*)=1 and bool_and(polname='scoped' and polcmd='*'
     and polpermissive and polroles='{0}'::oid[]
     and pg_get_expr(polqual,polrelid) is not distinct from
       $scope$(((tenant)::text = current_setting('m2.tenant'::text, true)) AND ((ns)::text = current_setting('m2.ns'::text, true)))$scope$
     and pg_get_expr(polwithcheck,polrelid) is not distinct from pg_get_expr(polqual,polrelid))
     from pg_policy where polrelid=guarded.oid)
   and not exists (select from pg_roles r where (left(r.rolname,3)='m2_' or left(r.rolname,4)='svc_')
     and (has_any_column_privilege(r.oid,guarded.oid,'UPDATE')
       or has_table_privilege(r.oid,guarded.oid,'DELETE,TRUNCATE,TRIGGER')
       or (r.rolname<>'m2_metering' and has_any_column_privilege(r.oid,guarded.oid,'INSERT')))))
   from pg_class guarded where relnamespace='tessora_m2'::regnamespace
   and relname in ('budget_liabilities','liability_events','postings'))
 and exists (select from pg_trigger where tgrelid='tessora_m2.postings'::regclass
   and tgname='enforce_liability' and tgenabled='O' and tgtype=7 and tgqual is null
   and tgfoid='tessora_m2.liability_fence()'::regprocedure)
 and (select not rolsuper and not rolbypassrls and not rolcanlogin from pg_roles where rolname='m2_metering')
 from (values ('liability_events','f7_liability_duties',7,false,$1::text),
 ('postings','f7_liability_duties',7,false,$1::text),
 ('postings','f7_liability_settlement',5,true,$2::text)) v(tbl,fn,kind,deferred,src)
 join pg_class c on c.relname=v.tbl and c.relnamespace='tessora_m2'::regnamespace
 join pg_trigger t on t.tgrelid=c.oid and t.tgname=v.fn
 join pg_proc p on p.oid=t.tgfoid and p.pronamespace=c.relnamespace and p.proname=v.fn
 join pg_database d on d.datname=current_database()`, body("$guard$"), body("$settlement$")).Scan(&ready)
	if err != nil {
		return err
	}
	if !ready {
		return denied
	}
	return nil
}
