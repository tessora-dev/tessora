package bpm

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
)

func verifyStatement(db store.Store, statement, signature string) bool {
	key, err := hex.DecodeString(db.ReconciliationKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return false
	}
	sig, err := hex.DecodeString(signature)
	return err == nil && hex.EncodeToString(sig) == signature && ed25519.Verify(key, []byte(statement), sig)
}

func recordMatches(ctx context.Context, tx pgx.Tx, p store.Principal, run, ref, sha string) error {
	var match bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM wf.reconciliation_record
 WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND reference=$4 AND evidence_sha256=$5
 AND revoked_at IS NULL FOR SHARE)`, p.Tenant, p.Namespace, run, ref, sha).Scan(&match)
	if err != nil {
		return err
	}
	if !match {
		return store.ErrDenied
	}
	return nil
}

// The external reconciler signs these exact JSON bytes after checking its
// independent record. Neither the private key nor any receipt is an API input.
type incidentStatement struct {
	KeyID          string `json:"keyId"`
	Protocol       string `json:"protocol"`
	Tenant         string `json:"tenant"`
	Namespace      string `json:"namespace"`
	Run            string `json:"run"`
	Release        string `json:"release"`
	Incident       string `json:"incident"`
	Code           string `json:"code"`
	Revision       int    `json:"revision"`
	Ledger         string `json:"ledgerSHA256"`
	Snapshot       string `json:"snapshotSHA256"`
	Action         string `json:"action"`
	Target         string `json:"target"`
	Proposer       string `json:"proposer"`
	MemberRevision int64  `json:"memberRevision"`
	Reference      string `json:"reference"`
	Evidence       string `json:"evidenceSHA256"`
	Expires        int64  `json:"expires"`
}

func prepareIncident(ctx context.Context, db store.Store, tx pgx.Tx, i store.Identity, cmd IncidentCommand, r store.Locked) (string, error) {
	s := r.State()
	if s.Status != "INCIDENT" || len(s.Events) == 0 || s.Events[len(s.Events)-1].Type == incidentProposed {
		return "", kernel.ErrConflict
	}
	ledger, err := db.CheckIncident(ctx, tx, i.Principal, cmd.Run, r)
	if err != nil {
		return "", err
	}
	if err = recordMatches(ctx, tx, i.Principal, cmd.Run, cmd.Reference, cmd.Evidence); err != nil {
		return "", err
	}
	return statement(db, i, cmd, s, ledger)
}

func statement(db store.Store, i store.Identity, cmd IncidentCommand, s kernel.State, ledger string) (string, error) {
	// A waiver consumes its reconciliation reference for that layer.
	// Final closure still requires its own signed statement under 0.13.
	if len(s.Undo) > 0 {
		for _, event := range s.Events {
			if event.Type == "COMPENSATION_WAIVED" && event.Data["reference"] == cmd.Reference {
				return "", store.ErrDenied
			}
		}
	}
	e, err := store.Opening(s)
	if err != nil {
		return "", err
	}
	code, _ := e.Data["code"].(string)
	if code == "" || e.ID == "" || s.Pending != "" || s.Digest == "" {
		return "", store.ErrEvidence
	}
	now := db.Clock().Unix()
	if cmd.Expires <= now || cmd.Expires > now+86400 {
		return "", kernel.ErrConflict
	}
	digest, err := registry.Digest(s)
	if err != nil {
		return "", store.ErrEvidence
	}
	stmt := incidentStatement{
		Protocol:       "tessora.workflow.incident.v1",
		KeyID:          store.Hash(db.ReconciliationKey),
		Tenant:         i.Tenant,
		Namespace:      i.Namespace,
		Run:            cmd.Run,
		Release:        s.Digest,
		Incident:       e.ID,
		Code:           code,
		Revision:       cmd.Revision,
		Snapshot:       digest,
		Ledger:         ledger,
		Action:         "close_failed",
		Target:         e.ID,
		Proposer:       i.Actor,
		MemberRevision: i.Revision(),
		Reference:      cmd.Reference,
		Evidence:       cmd.Evidence,
		Expires:        cmd.Expires,
	}
	if n := len(s.Undo); n > 0 {
		stmt.Action = "waive_top"
		stmt.Target = s.Undo[n-1].Visit
		if stmt.Target == "" || store.ForwardVisit(s, s.Undo[n-1]).State != "SUCCEEDED" {
			return "", store.ErrEvidence
		}
	}
	raw, err := json.Marshal(stmt)
	return string(raw), err
}

func decideIncident(ctx context.Context, db store.Store, tx pgx.Tx, i store.Identity, cmd IncidentCommand, r store.Locked, s *kernel.State) error {
	if len(s.Events) < 2 {
		return kernel.ErrConflict
	}
	last := s.Events[len(s.Events)-1]
	if last.Type != incidentProposed || last.Data["proposal"] != cmd.Proposal {
		return kernel.ErrConflict
	}
	proof, _ := last.Data["statement"].(string)
	signature, _ := last.Data["signature"].(string)
	var stmt incidentStatement
	if store.Hash(proof) != cmd.Proposal || json.Unmarshal([]byte(proof), &stmt) != nil {
		return store.ErrEvidence
	}
	if stmt.Proposer == i.Actor {
		return store.ErrDenied
	}
	var actor string
	err := tx.QueryRow(ctx, `SELECT actor FROM wf.history WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND sequence=$4
 AND id=$5 AND event_type=$6 AND payload=$7`, i.Tenant, i.Namespace, cmd.Run, last.Sequence, last.ID, incidentProposed, last.Data).Scan(&actor)
	if err != nil {
		return err
	}
	if actor != stmt.Proposer {
		return store.ErrEvidence
	}
	data := store.Object{"proposal": cmd.Proposal, "reference": stmt.Reference, "target": stmt.Target, "revision": cmd.Revision}
	// An expired assertion or a revoked proposer can still be rejected, so
	// operators can start a fresh review without changing the original facts.
	if cmd.Action == "reject" {
		db.Event(s, "INCIDENT_REVIEW_REJECTED", data)
		return nil
	}
	ledger, err := db.CheckIncident(ctx, tx, i.Principal, cmd.Run, r)
	if err != nil {
		return err
	}
	if err = recordMatches(ctx, tx, i.Principal, cmd.Run, stmt.Reference, stmt.Evidence); err != nil {
		return err
	}
	var role string
	err = tx.QueryRow(ctx, `SELECT role FROM wf.member WHERE tenant=$1 AND ns=$2 AND actor=$3
 AND active AND revision=$4 FOR SHARE`, i.Tenant, i.Namespace, actor, stmt.MemberRevision).Scan(&role)
	if err == pgx.ErrNoRows || err == nil && !rules(db).Operator(role) {
		return store.ErrDenied
	}
	if err != nil {
		return err
	}
	prior := *s
	prior.Events = prior.Events[:len(prior.Events)-1]
	proposer := i.As(actor, stmt.MemberRevision)
	original := IncidentCommand{Run: cmd.Run, Revision: cmd.Revision - 1, Reference: stmt.Reference, Evidence: stmt.Evidence, Expires: stmt.Expires}
	expected, err := statement(db, proposer, original, prior, ledger)
	if err != nil {
		return err
	}
	if expected != proof || !verifyStatement(db, proof, signature) {
		return store.ErrDenied
	}
	if len(s.Undo) > 0 {
		s.Undo = s.Undo[:len(s.Undo)-1]
		db.Event(s, "COMPENSATION_WAIVED", data)
	} else {
		s.Status = "FAILED"
		s.AfterUndo = ""
		db.Event(s, "INCIDENT_CLOSED_FAILED", data)
	}
	return nil
}
