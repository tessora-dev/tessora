// Package layers holds what the two halves of the phase 3a gate share. The
// half that links no module is tests/layers/core. The half with the process
// management module is in internal/transport. This package imports nothing,
// so that either half can use it.
package layers

// HumanFlow is the nodes of a flow that stops at a human node. With the
// process management module it waits for a manager. Without it no handler
// is registered and the run stops with an incident.
const HumanFlow = `- {id: first, kind: human, assign: managerOfRequester, bind: {amount: $input.amount, currency: $input.currency}, edges: {approve: done, return: first}, maxVisits: 2}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
`
