package shadow

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"

	"example.com/tessora/internal/native"
)

// LostReply records uncertainty under the effect role. All recovery operations
// are lookups. There is deliberately no provider submission API here.
func (s *Simulation) LostReply(ctx context.Context, key string) error {
	return s.transact(ctx, func(t *transaction) error {
		return t.one(`update effects set state='UNKNOWN',version=version+1,changed_at=clock_timestamp(),execute_by=null
 where tenant='company' and ns='demo' and operation_key=$1 and state='EXECUTING'`, key)
	})
}

type Lookup struct{ Key, Intent, ID string }

func (s *Simulation) ReserveLookup(ctx context.Context, key string) (Lookup, error) {
	var q Lookup
	e := s.transact(ctx, func(t *transaction) error {
		if e := t.row(`update effects set state='RECONCILING',version=version+1,changed_at=clock_timestamp()
 where tenant='company' and ns='demo' and operation_key=$1 and state='UNKNOWN' returning operation_key,intent,id`, key).Scan(&q.Key, &q.Intent, &q.ID); e != nil {
			return e
		}
		return t.one(`insert into lookup_slots select tenant,ns,effect_id,1,run,recorded_at,clock_timestamp()
 from effect_history where effect_id=$1 and state='UNKNOWN'`, q.ID)
	})
	if e != nil {
		return Lookup{}, e
	}
	return q, nil
}

// The fixture harness enrolls a public key for a specific adapter separately
// from the lookup response. No enrollment means no automatic confirmation.
type fixtureProvider struct {
	adapter string
	public  ed25519.PublicKey
}

func (q Lookup) binding(adapter string) string {
	return native.Digest([]string{"company", "demo", adapter, q.ID})
}

func (p fixtureProvider) verified(q Lookup, adapter string, evidence obj) bool {
	id, _ := evidence["ID"].(string)
	encoded, _ := evidence["Signature"].(string)
	if len(p.public) != ed25519.PublicKeySize || p.adapter == "" || adapter != p.adapter || len(evidence) != 4 ||
		id == "" || len(id) > 256 || evidence["Key"] != q.Key || evidence["Intent"] != q.Intent {
		return false
	}
	sig, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || base64.StdEncoding.EncodeToString(sig) != encoded {
		return false
	}
	message, _ := json.Marshal([]string{"tessora.fixture.receipt.v1", q.binding(adapter), q.Key, q.Intent, id})
	return ed25519.Verify(p.public, message, sig)
}

// ResolveFixture consumes the one reserved lookup of this test profile.
// The receipt must come from the enrolled disposable provider.
func (s *Simulation) ResolveFixture(ctx context.Context, q Lookup, evidence obj) error {
	return s.transact(ctx, func(t *transaction) error {
		var version int
		var budget int
		var adapter string
		if e := t.row(`select e.version,p.max_calls,e.adapter from effects e join lookup_slots l on l.effect_id=e.id join recovery_profiles p on p.run=l.run
 where e.tenant='company' and e.ns='demo' and e.id=$1 and e.operation_key=$2 and e.intent=$3
 and e.state='RECONCILING' and l.ordinal=1 for update of e`, q.ID, q.Key, q.Intent).Scan(&version, &budget, &adapter); e != nil {
			return e
		}
		if budget != 1 {
			return native.Denied
		}
		id, _ := evidence["ID"].(string)
		if !s.provider.verified(q, adapter, evidence) {
			return t.one("update effects set state='MANUAL_REVIEW',version=version+1,changed_at=clock_timestamp() where tenant='company' and ns='demo' and id=$1 and version=$2", q.ID, version)
		}
		digest := hash(evidence)
		if e := t.one(`insert into effect_evidence(tenant,ns,effect_id,effect_version,disposition,evidence_kind,evidence_ref,evidence_revision,evidence_digest,provider_ref,recorded_at)
 values('company','demo',$1,$2,'confirmed','transfer_receipt',$3,1,$4,$5,clock_timestamp())`, q.ID, version+1, id, digest, id); e != nil {
			return e
		}
		return t.one(`update effects set state='CONFIRMED',version=version+1,changed_at=clock_timestamp(),receipt=$2,evidence_digest=$3,provider_ref=$4
 where tenant='company' and ns='demo' and id=$1 and version=$5`, q.ID, id, digest, id, version)
	})
}
