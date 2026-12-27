package store

import (
	"context"
	"crypto/rand"

	"github.com/jackc/pgx/v5"
)

// A target token commits locally before touching the external authority.
// It is deliberately absent from the source dump. A failed activation can
// retry with the same token, even after loss of the authority's response.
func (db Store) target(ctx context.Context, p Principal, epoch, digest string) (string, error) {
	var token string
	err := db.transaction(ctx, p, func(tx pgx.Tx) error {
		if err := lockOps(ctx, tx, p, "restore", true); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO wf.restore_target(tenant,ns,epoch,digest,database_id)
 SELECT tenant,ns,epoch,digest,d.oid FROM wf.restore_check s JOIN pg_database d ON d.datname=current_database()
 WHERE tenant=$1 AND ns=$2 AND epoch=$3 AND digest=$4 AND NOT resumed
 AND dbname<>current_database() AND database_id<>d.oid AND wf_security.single_cell()
 AND NOT EXISTS (SELECT FROM wf.restore_check WHERE tenant=$1 AND ns=$2 AND resumed)
 ON CONFLICT DO NOTHING`, p.Tenant, p.Namespace, epoch, digest)
		if err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT target::text FROM wf.restore_target WHERE tenant=$1 AND ns=$2 AND epoch=$3 AND digest=$4 AND database_id=(SELECT oid FROM pg_database WHERE datname=current_database())`, p.Tenant, p.Namespace, epoch, digest).Scan(&token)
	})
	return token, err
}

// The witness is a separately provisioned database, never an argument
// supplied by a restore caller. Verify both sessions reach the same primary.
func (db Store) witness(ctx context.Context, tx pgx.Tx, p Principal, dbname string, oid uint32) (*pgx.Conn, string, error) {
	cfg := db.Pool.Config().ConnConfig.Copy()
	cfg.Database = "tessora_witness"
	nonce := rand.Text()
	var pid int
	if err := tx.QueryRow(ctx, "SELECT pg_backend_pid() FROM set_config('application_name',$1,true)", nonce).Scan(&pid); err != nil {
		return nil, "", err
	}
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, "", err
	}
	var identity string
	err = c.QueryRow(ctx, `SELECT identity::text FROM custody.scope WHERE tenant=$1 AND ns=$2
 AND current_database()='tessora_witness' AND session_user='recovery' AND current_user=session_user
 AND NOT pg_is_in_recovery() AND current_setting('synchronous_commit')='on'
 AND NOT has_table_privilege('custody.scope','UPDATE,INSERT,DELETE,TRUNCATE')
 AND NOT has_table_privilege('custody.activation','UPDATE,DELETE,TRUNCATE')
 AND EXISTS(SELECT FROM pg_stat_activity WHERE pid=$3 AND datname=$4 AND datid=$5 AND application_name=$6 AND usename=session_user)`, p.Tenant, p.Namespace, pid, dbname, oid, nonce).Scan(&identity)
	if err != nil {
		c.Close(ctx)
		return nil, "", ErrDenied
	}
	return c, identity, nil
}

// This commit intentionally precedes activation. No timeout releases a
// winner. The losing copy cannot take over after a post-claim crash.
func reserveTarget(ctx context.Context, c *pgx.Conn, digest, dbname string, oid uint32, target string) error {
	if _, err := c.Exec(ctx, `INSERT INTO custody.activation(digest,destination,dbname,target) VALUES($1,$2,$3,$4::uuid) ON CONFLICT DO NOTHING`, digest, oid, dbname, target); err != nil {
		return err
	}
	return verifyWinner(ctx, c, digest, dbname, oid, target)
}
func verifyWinner(ctx context.Context, c *pgx.Conn, digest, dbname string, oid uint32, target string) error {
	var won bool
	if err := c.QueryRow(ctx, `SELECT EXISTS(SELECT FROM custody.activation WHERE digest=$1 AND destination=$2 AND dbname=$3 AND target::text=$4)`, digest, oid, dbname, target).Scan(&won); err != nil {
		return err
	}
	if !won {
		return ErrDenied
	}
	return nil
}
