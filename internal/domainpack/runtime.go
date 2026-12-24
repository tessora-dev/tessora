package domainpack

// HumanPolicy is native application code registered at startup. It only
// receives scalar evidence, never a transaction or an authenticated identity.
type HumanPolicy interface {
	AssignmentKind(assign string) string
	ValidAssignment(kind, amount, currency string) bool
}

// LabProjection produces synthetic model input only. It has no access to
// case storage, approval records or reconciliation.
type LabProjection func(document []byte) (map[string]any, error)

type Runtime struct {
	LabAgent          func(capability string) LabProjection
	DesignMocks       func() map[string]any
	Human             HumanPolicy
	Correlation       string
	CompareOnApproval string
}

func (p *Pack) WithRuntime(r Runtime) *Pack {
	configured := *p
	configured.runtime = r
	return &configured
}

func (p *Pack) AssignmentKind(assign string) string {
	if p == nil || p.runtime.Human == nil || assign == "" {
		return ""
	}
	return p.runtime.Human.AssignmentKind(assign)
}

func (p *Pack) ValidAssignment(kind, amount, currency string) bool {
	return p != nil && p.runtime.Human != nil && p.HasReaders(kind) &&
		p.runtime.Human.ValidAssignment(kind, amount, currency)
}

func (p *Pack) CompareOnApproval(kind string) bool {
	return p != nil && p.extensions.AgentCatalog && kind != "" && kind == p.runtime.CompareOnApproval
}

// SignalBinding requires an explicit correlation in addition to the source
// used for alert routing. A declaration alone cannot admit events.
func (p *Pack) SignalBinding() (source, correlation string, ok bool) {
	if p == nil || p.SignalSource() == "" || p.runtime.Correlation == "" {
		return "", "", false
	}
	return p.SignalSource(), p.runtime.Correlation, true
}

func (p *Pack) LabAgent(capability string) LabProjection {
	if p == nil || !p.extensions.AgentCatalog || p.runtime.LabAgent == nil || capability == "" {
		return nil
	}
	return p.runtime.LabAgent(capability)
}

func (p *Pack) DesignMocks() map[string]any {
	if p == nil || p.runtime.DesignMocks == nil {
		return map[string]any{"text": "sample"}
	}
	return p.runtime.DesignMocks()
}
