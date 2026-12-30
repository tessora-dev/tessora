# Decision tables and explanations

The evaluator implements interval-1, a restricted decision-table profile. It shares concepts with DMN hit policies. No FEEL evaluation, DMN XML interchange, arbitrary expressions, floating-point arithmetic, external lookups or implicit locale conversion are defined.

A table declares one required field, a unit token, an inclusive integer domain [minimum, maximum], a totality flag and ordered rules. The domain is within 0 through 9007199254740991. A rule has a unique ID, inclusive lower bound, exclusive upper bound or null for the remainder of the domain, and one token output. Validate minimum ≤ maximum. Reject empty ranges, out-of-domain starts and an explicit upper bound beyond maximum + 1. Use checked wider intermediates. A rule ending at the inclusive maximum excludes that value unless its upper is null or maximum + 1.

1. Resolve H(table) and require a matching field and unit. Reject missing, negative, fractional, out-of-range or incorrectly typed inputs. Never coerce a string to an integer.
2. Validate rules before publication by sorting a temporary view by lower endpoint, retaining declaration order for evaluation. Sweep endpoints, processing ends before starts. For total tables require continuous coverage over the domain. For UNIQUE reject any overlap even with equal outputs. Report the first offending later declaration by zero-based JSON Pointer.
3. Evaluate immutable rules in source order. UNIQUE requires exactly one hit. FIRST selects the earliest match. COLLECT emits every hit in declaration order, preserving duplicate outputs. Record corresponding rule IDs. For an uncovered non-total table only COLLECT may return an empty list. Other misses block routing. A choice cannot consume COLLECT. Never pick a fallback on invalid data.
4. Record H(table), H(decision-input), ordered matches and outputs, and engine version with the case activation. The read-only evaluation endpoint returns the same structure without a journal write. Re-evaluation during replay must use the pinned table and compare the complete canonical result. A changed table requires a new version and release.

| Input | Unit | Declared boundary | Result |
|---|---|---|---|
| 69 | points | [0,70) | standard |
| 70 | points | [70,100] | enhanced |
| 100 | points | Closed upper domain | enhanced |
| 101 | points | Out of domain | invalid_binding |

For the optional award table, the source accounting unit is whole TWD with scale zero. The reference adapter maps TWD to the token twd explicitly. The threshold applies to the selected price, not the initial requested amount. An eligibility decision chooses a required role. The role resolution and actual human vote are mandatory separate operations.
