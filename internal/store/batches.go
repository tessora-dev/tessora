package store

import (
	"context"

	"example.com/tessora/internal/kernel"
	"github.com/jackc/pgx/v5"
)

func saveProgress(ctx context.Context, tx pgx.Tx, p Principal, root string, b batchProgress) error {
	_, err := tx.Exec(ctx, `INSERT INTO wf.chain_batch(tenant,ns,root,epoch,phase,next_gen,keep_count,ticket,changed)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, p.Tenant, p.Namespace, root, b.Epoch, b.Phase, b.Next, b.Keep, b.Ticket, b.Changed)
	return err
}

// The old all-in-one command shares the completed-tail lock and invalidates
// all outstanding batch targets, even if the layout did not change.
func legacyBatch(ctx context.Context, tx pgx.Tx, p Principal, root string, n, changed int, cmd RecoveryCommand) error {
	var phase string
	var epoch int
	err := tx.QueryRow(ctx, `SELECT phase,epoch FROM wf.chain_batch WHERE tenant=$1 AND ns=$2 AND root=$3 ORDER BY epoch DESC LIMIT 1`, p.Tenant, p.Namespace, root).Scan(&phase, &epoch)
	if err != nil && err != pgx.ErrNoRows {
		return err
	}
	if phase == "check" || phase == "apply" {
		return kernel.ErrConflict
	}
	return saveProgress(ctx, tx, p, root, batchProgress{Epoch: epoch + 1, Phase: "done", Next: n, Changed: changed, Keep: *cmd.Keep, Ticket: cmd.Reference})
}

// Pass one checks the complete sealed chain before any rewrite. Pass two
// rechecks the local evidence under lock and verifies every write. The tail
// stays full. Commit the receipt, audit and checkpoint together per request.
func advanceBatch(ctx context.Context, tx pgx.Tx, p Principal, id, owner string, cmd RecoveryCommand, out Object) error {
	var isolation string
	if err := tx.QueryRow(ctx, "SHOW transaction_isolation").Scan(&isolation); err != nil {
		return err
	}
	if isolation != "read committed" {
		return ErrDenied
	}
	h, err := headFor(ctx, tx, p, id, owner)
	if err != nil {
		return err
	}
	if h.Latest != id || h.Status != "COMPLETED" || h.Last == 0 || cmd.Target != h.Target {
		return kernel.ErrConflict
	}
	b := &h.Batch
	if b.active() && cmd.Reference != b.Ticket {
		return kernel.ErrConflict
	}
	if cmd.Action == "abortBatch" {
		if !b.active() {
			return kernel.ErrConflict
		}
		b.Phase = "aborted"
	} else {
		if !b.active() {
			*b = batchProgress{Epoch: b.Epoch, Phase: "check", Keep: *cmd.Keep, Ticket: cmd.Reference}
		}
		if *cmd.Keep != b.Keep {
			return kernel.ErrConflict
		}
		apply := b.Phase == "apply"
		end := h.Last
		if apply {
			end--
		}
		lo, hi := b.Next, min(end, b.Next+cmd.Limit-1)
		if lo < 0 || lo > hi {
			return ErrEvidence
		}
		var ids, changing, digests []string
		var desired []bool
		var before []segmentInfo
		err = h.span(ctx, tx, p, owner, lo, hi, apply, func(f chainFrame) {
			ids = append(ids, f.ID)
			want := f.Generation < h.Last-b.Keep
			before = append(before, f.segmentInfo)
			if f.Compacted != want {
				changing = append(changing, f.ID)
				digests = append(digests, f.Checkpoint)
				desired = append(desired, want)
			}
		})
		if err != nil {
			return err
		}
		// A completed tail can gain an effect series between calls. Its
		// FOR UPDATE lock also serializes us against PrepareEffects (FOR SHARE).
		// Never rely on the preflight pass for this mutable eligibility check.
		if apply {
			ids = append(ids, h.Latest)
		}
		if err = eligibleTree(ctx, tx, p, ids); err != nil {
			return err
		}
		if apply && len(changing) > 0 {
			tag, e := tx.Exec(ctx, `UPDATE wf.runs r SET snapshot=CASE WHEN v.pack
    THEN (r.snapshot-'Events')||jsonb_build_object('HistoryRef',v.digest)
    ELSE (r.snapshot-'HistoryRef')||jsonb_build_object('Events',`+eventArray+`) END
    FROM unnest($3::text[],$4::text[],$5::boolean[]) v(id,digest,pack)
    WHERE r.tenant=$1 AND r.ns=$2 AND r.id=v.id AND r.state='CONTINUED'`, p.Tenant, p.Namespace, changing, digests, desired)
			if e != nil {
				return e
			}
			if tag.RowsAffected() != int64(len(changing)) {
				return ErrEvidence
			}
			valid := true
			err = h.span(ctx, tx, p, owner, lo, hi, false, func(f chainFrame) {
				prior := before[f.Generation-lo]
				prior.Compacted = f.Generation < h.Last-b.Keep
				if prior != f.segmentInfo {
					valid = false
				}
			})
			if err != nil {
				return err
			}
			if !valid {
				return ErrEvidence
			}
			b.Changed += len(changing)
		}
		b.Next = hi + 1
		if hi == end {
			if apply {
				b.Phase = "done"
			} else {
				b.Phase = "apply"
				b.Next = 0
			}
		}
	}
	b.Epoch++
	out["revision"] = h.Revision
	out["root"] = h.Root
	out["batch"] = *b
	out["target"] = h.target(p)
	return saveProgress(ctx, tx, p, h.Root, *b)
}
