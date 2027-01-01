package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// The reference to a case's document. Cases belong to internal/bpm. The
// reference stays here while agent turns and purchase commands, which are
// still in this package, read it (work list items 38 and 39).

type DocumentRef struct {
	ID            string `json:"documentId"`
	Artifact      string `json:"artifactId"`
	ObjectVersion string `json:"objectVersion"`
	Digest        string `json:"digest"`
	Version       int64  `json:"version"`
	Size          int64  `json:"size"`
}

func document(ctx context.Context, tx pgx.Tx, p Principal, id string, version int64) (DocumentRef, error) {
	var d DocumentRef
	var status string
	err := tx.QueryRow(ctx, `SELECT d.id,d.artifact_id,a.object_version,d.digest,d.version,a.size,a.status
 FROM wf.case_document d JOIN wf.artifacts a ON (a.tenant,a.ns,a.id,a.digest)=(d.tenant,d.ns,d.artifact_id,d.digest)
 WHERE d.tenant=$1 AND d.ns=$2 AND d.case_id=$3 AND d.kind='request' AND d.version=$4 FOR SHARE OF a`, p.Tenant, p.Namespace, id, version).Scan(&d.ID, &d.Artifact, &d.ObjectVersion, &d.Digest, &d.Version, &d.Size, &status)
	if err == pgx.ErrNoRows || err == nil && status != "COMMITTED" {
		return d, ErrEvidence
	}
	return d, err
}

// Document is the committed request document of a case at a version.
func Document(ctx context.Context, tx pgx.Tx, p Principal, id string, version int64) (DocumentRef, error) {
	return document(ctx, tx, p, id, version)
}
