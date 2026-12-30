# Data contracts and expressions

> **Status · Baseline · 0.1 baseline for `wf/v1`.** Target design: [authoring](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/authoring.md), [engineering execution contracts](../spec/tessora-0.6.1/spec/engineering/docs/execution.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

Every capability has versioned JSON Schema 2020-12 object ports. The registry resolves references offline against the release lock. Accept only registered schemas. A wire object is validated both before dispatch and before its output can affect control flow.

## Binding grammar
A binding is a literal JSON value or a string beginning with a dollar path. Two leading dollar signs escape a literal. Paths traverse identifiers separated by dots. Use a dedicated map for arrays. No implicit traversal, interpolation or secret expansion.

|Path|Visibility|
|---|---|
|$input, $case|Original input and authorized case projection|
|$nodes.NAME.output|Single dominating activity output in the current scope|
|$item, $index|Map iteration input and original index|
|$vars, $error|Versioned local variables and caught error|
|$execution, $identity|Server-derived IDs and limited actor facts|

## Type rules
Accept identical schema digests and integer widening to number. For objects, every required target property must be guaranteed and compatible. Reject extra outputs for closed targets unless explicitly projected. Check collection cardinality, currency, media type and vector dimensions. When compatibility cannot be proven, require an explicit converter. Optional outputs need a guard or fallback.

Missing, null, false, zero and empty strings are distinct. Apply declared defaults to absent inputs before validation and record the normalized input. Never coerce an explicit null. Decimal money uses currency plus a canonical unsigned decimal string. Compare in minor units with checked arithmetic.

## Expression boundaries
Implement simple references first. M3 guards support bounded CEL over projected JSON with no network, clock or random functions. DMN tables use a separate restricted comparison grammar. Unknown expressions fail compilation. Syntactic defaults cannot substitute for authority or approval.
