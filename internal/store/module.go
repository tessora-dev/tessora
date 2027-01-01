package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/sdk/go/effect"
)

// The layers of ADR 008. This package is the orchestration core and is always
// installed. A module, such as process management in internal/bpm, is a
// package that the binary registers on the Store. The core does not import a
// module. It reaches one only through what the binary registered, and a
// module reaches the core only through exported names, most of them in this
// file. A module's code runs in the core's transaction, so what it writes
// commits or fails with the transition of the run.

// Request is one call of an Operation. Transport owns the route, the
// credentials and the shape of the answer. The module owns the body.
type Request struct {
	Scope       Principal
	Credentials Credentials
	Op, ID, Key string
	// Session is the NewChat-Session header of a card action.
	Session string
	// Body is the body of a POST, not yet checked against the operation's
	// schema. The module checks it and answers kernel.ErrInput.
	Body []byte
}

// Operation is an API operation that a module serves. Transport mounts its
// route only when the binary registered it in Store.Operations.
type Operation func(ctx context.Context, db Store, r Request) (any, error)

// Identity is a member's authenticated session inside Access.
type Identity = identity

func (i identity) Ref() string                         { return i.ref }
func (i identity) Revision() int64                     { return i.revision }
func (i identity) Expiry() time.Time                   { return i.expiry }
func (i identity) Allows(resource, action string) bool { return i.allows(resource, action) }

// As is the same session seen as another member at a stated revision. A
// module uses it to rebuild what an earlier actor signed, never to act.
func (i identity) As(actor string, revision int64) Identity {
	i.Actor, i.revision = actor, revision
	return i
}

// Access is the entry for a member's session. It authenticates, runs fn in
// the scoped transaction and writes the audit row.
func (db Store) Access(ctx context.Context, scope Principal, c Credentials, op, id string, fn func(pgx.Tx, Identity) (any, error)) (any, error) {
	return db.access(ctx, scope, c, op, id, fn)
}

// Scoped runs fn in a transaction of the principal's scope, after the
// admission checks of an ordinary operation.
func (db Store) Scoped(ctx context.Context, p Principal, fn func(pgx.Tx) error) error {
	return db.scoped(ctx, p, fn)
}

// Clock is the store's time.
func (db Store) Clock() time.Time { return db.now() }

// Hash is the hex SHA-256 that the store uses for references.
func Hash(s string) string { return hash(s) }

// InitiatorSQL selects the initiator of a run from its first event, h.
const InitiatorSQL = initiatorSQL

// Locked is a run read under its lock.
type Locked = locked

func (r locked) State() kernel.State { return r.state }
func (r locked) Revision() int       { return r.revision }
func (r locked) Release() string     { return r.release }

// LockRun locks a run and reads its state with the whole history.
func LockRun(ctx context.Context, tx pgx.Tx, p Principal, id string) (Locked, error) {
	return lockRun(ctx, tx, p, id)
}

// Event appends an event to a state that Persist has not written yet.
func (db Store) Event(s *kernel.State, kind string, data Object) { db.event(s, kind, data) }

// Persist writes the change from old to s, with its events, in tx.
func (db Store) Persist(ctx context.Context, tx pgx.Tx, p Principal, run string, old, s kernel.State) error {
	return db.persist(ctx, tx, p, run, old, s)
}

// CheckIncident compares a run in INCIDENT with its event rows and refuses
// active descendants and native effects. It returns the digest of the ledger.
func (db Store) CheckIncident(ctx context.Context, tx pgx.Tx, p Principal, run string, r Locked) (string, error) {
	return db.checkIncident(ctx, tx, p, run, r)
}

// Opening is the event that opened the current incident of a state.
func Opening(s kernel.State) (kernel.Event, error) { return opening(s) }

// ForwardVisit is the visit that an entry of the compensation stack undoes.
func ForwardVisit(s kernel.State, u kernel.Undo) kernel.Visit { return forwardVisit(s, u) }

// ReviewPolicy holds the scope's incident policy row against rotation and
// refuses when its key is not the configured one.
func (db Store) ReviewPolicy(ctx context.Context, tx pgx.Tx, p Principal) error {
	return db.reviewPolicy(ctx, tx, p)
}

// EffectPolicy refuses an effect series unless recovery is on, a valid
// reconciliation key is configured and the scope's policy row agrees.
func (db Store) EffectPolicy(ctx context.Context, tx pgx.Tx, p Principal) error {
	return db.effectPolicy(ctx, tx, p)
}

// Series is the ledger of one run's external writes, read under its lock.
type Series = series

func (s series) Initiator() string { return s.initiator }
func (s series) Creator() string   { return s.creator }
func (s series) Actor() string     { return s.actor }

// Request is the provider request of the current step.
func (s series) Request(ctx context.Context, tx pgx.Tx, p Principal) (effect.Request, error) {
	return s.request(ctx, tx, p)
}

func (db Store) LoadSeries(ctx context.Context, tx pgx.Tx, p Principal, run string) (Series, error) {
	return db.loadSeries(ctx, tx, p, run)
}

func (db Store) AppendEffect(ctx context.Context, tx pgx.Tx, p Principal, s *Series, q effect.Request, outcome, state, receipt, ref string) error {
	return db.appendEffect(ctx, tx, p, s, q, outcome, state, receipt, ref)
}

func (db Store) SettleEffect(ctx context.Context, tx pgx.Tx, p Principal, s *Series, q effect.Request, f effect.Fact, ref string) error {
	return db.settleEffect(ctx, tx, p, s, q, f, ref)
}

// WaitHandler serves one kind of waiting node for a module. Both calls run
// in the transaction that moves the run, so the handler's rows commit or
// fail with it. The handler answers the wait later with Reply.
type WaitHandler interface {
	// Open is called when a node of the handler's kind opens.
	Open(w *Wait) error
	// Timer is called when a timer that the handler set on the wait is due.
	Timer(w *Wait, kind string) error
}

// Wait is the waiting visit that a handler is given.
type Wait struct {
	Ctx       context.Context
	Tx        pgx.Tx
	DB        Store
	Principal Principal
	Run       string
	Visit     kernel.Visit
	Node      compiler.Node
	Plan      kernel.Plan
	// State is the run as the core will write it after the call.
	State kernel.State
	w     transition
}

// Block stops the run with an incident of the given code.
func (w *Wait) Block(code string) { w.State = w.w.reducer.Block(w.State, code) }

// Event appends an event to the run.
func (w *Wait) Event(kind string, data Object) { w.w.event(&w.State, kind, data) }

// SetTimer sets a named timer on the wait. Timer is called when it is due.
func (w *Wait) SetTimer(kind string, after time.Duration) error {
	return w.w.timer(w.Visit, kind, after, "")
}

// CaseHandler is what the evidence entry asks of the module that owns cases.
type CaseHandler interface {
	// View is the owner's view of a case.
	View(ctx context.Context, db Store, tx pgx.Tx, i Identity, id string) (Object, error)
	// Attach creates a case from a verified upload, or replaces its document.
	Attach(ctx context.Context, db Store, tx pgx.Tx, i Identity, id string, cmd EvidenceCommand) (Object, error)
	// CanReview says whether a member who does not own the document may read it.
	CanReview(ctx context.Context, db Store, tx pgx.Tx, i Identity, caseID, artifactID string) error
}

// Member is an identity that the store itself resolved, with no session. A
// handler uses it to check a rule on behalf of the system or of a member it
// read from the directory. Scoped says whether permissions apply to it.
func (db Store) Member(p Principal, scoped bool) Identity {
	i := identity{Principal: p, pack: db.Pack}
	if scoped {
		i.domain = p.Tenant + "/" + p.Namespace
	}
	return i
}

// ReadObject reads a stored object and checks its size and digest.
func (db Store) ReadObject(ctx context.Context, version, digest string, size int64) ([]byte, error) {
	return db.read(ctx, artifact{version: version, digest: digest, size: size})
}

// Decided tells the core that a module recorded a decision on a case, in the
// module's transaction. The core passes it on: today to the agent turns that
// a Pack starts on approval, which are still in this package (item 39).
func (db Store) Decided(ctx context.Context, tx pgx.Tx, p Principal, caseID, kind, action, actor string) error {
	if db.Agents && action == "approve" && db.Pack.CompareOnApproval(kind) && caseID != "" {
		return db.beginAgent(ctx, tx, p, caseID, db.Pack.AgentFlow().OnApproval, actor)
	}
	return nil
}

// ReviewProposed is the event of a pending review by two people. The module
// writes it, and the core refuses a waiver by one operator while it stands.
const ReviewProposed = reviewProposed

// Reply answers a waiting visit on the named edge and continues the run, in
// the caller's transaction. The release is the one the wait was opened under.
func (db Store) Reply(ctx context.Context, tx pgx.Tx, p Principal, run, visit, release, edge string, out Object) error {
	return db.reply(ctx, tx, p, run, visit, release, edge, out)
}

// Document is the committed request document of a case at a version.
func Document(ctx context.Context, tx pgx.Tx, p Principal, id string, version int64) (DocumentRef, error) {
	return document(ctx, tx, p, id, version)
}

// AgentReview is the state of the agent turn that a Pack starts on a case's
// document, when agent turns are on and one exists.
func (db Store) AgentReview(ctx context.Context, tx pgx.Tx, p Principal, caseID string, version int64) (string, bool, error) {
	return db.agentReview(ctx, tx, p, caseID, version)
}

// The actions that one operator can take on an incident.
const (
	IncidentRestart = "restart"
	IncidentWaive   = "waive"
	IncidentClose   = "close"
)

// IncidentPolicy says who recovers a run, and which actions on an incident
// one operator may take without a second person. The core asks it before
// each recovery command. It can only refuse. Whatever it answers, the core
// lets one operator neither waive nor close in a scope that requires two
// people, beside a proposal, or, for a close, while a compensation is
// outstanding.
type IncidentPolicy interface {
	// Operator reports whether a member with this role recovers runs.
	Operator(role string) bool
	// Own reports whether the person who started a run may recover it.
	Own() bool
	// Alone reports whether one operator may take the action.
	Alone(action string) bool
}

// Operators is the incident policy of the core alone. One operator restarts
// a failed child run, waives a compensation, and closes an incident as
// failed when no compensation is outstanding.
type Operators struct {
	// Role is the role that recovers runs, workflow-operator when empty.
	Role string
	// Initiator lets the person who started a run recover it.
	Initiator bool
}

func (o Operators) Operator(role string) bool {
	if o.Role == "" {
		return role == "workflow-operator"
	}
	return role == o.Role
}

func (o Operators) Own() bool { return o.Initiator }

func (Operators) Alone(string) bool { return true }

// IncidentRules is the incident policy in force, the core's own when the
// binary set none.
func (db Store) IncidentRules() IncidentPolicy {
	if db.Incidents == nil {
		return Operators{}
	}
	return db.Incidents
}
