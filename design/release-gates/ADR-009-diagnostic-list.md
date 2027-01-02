# ADR 009 · A source's diagnostics are a list

**Decided by the owner on 2 January 2027: the specification changes, not the code.**
The wording of this record was written by an agent after the decision. It closes the
question that item 47 of the [work list](../worklist.md) left with the owner, recorded
as "Diagnostics of a source" in
[implementation status](../../docs/implementation-status.md).

## Context

"Sources and diagnostics" in
[authoring](../../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/authoring.md)
of the 0.6.1 snapshot says:

> Every invalid input yields a stable code, JSON pointer, explanation and optional
> source range. Root pointer is the empty string. A duplicate points at the repeated
> key. Report the first error by validation phase and then escaped pointer and
> diagnostic code. Never return an internal lookup exception as successful rejection.

So a source with several errors gives one, and its author corrects them one at a
time. On 1 January 2027 the owner accepted item 47: report every problem in a node's
`bind` at once. The `wf/v1` compiler does that since that item was merged. From then on
the code did something the specification does not have, and the owner had to say which
side changes.

## Decision

The fourth sentence of that paragraph, "Report the first error by validation phase
and then escaped pointer and diagnostic code", is replaced by the rules below. The
rest of the paragraph stands.

1. An error in a field of a node's `bind` does not end validation. It is reported at
   the pointer of its field, and validation goes on. One pointer of one node carries at
   most one error.
2. Any other error ends validation, as in the snapshot. It is reported after the
   errors of rule 1 that were found before it.
3. The errors are reported in the order in which the replaced sentence chose the
   first: by validation phase, then escaped pointer, then diagnostic code. The first
   entry is the error that the sentence selected. A source with one error yields that
   error alone, as before.
4. At most 100 errors of rule 1 are reported. When there are more, the list holds the
   first 100, then the error of rule 2 if there is one, and ends with one `LIMIT`
   diagnostic at `/nodes` which says that the list was cut.
5. The list of a source does not depend on the order of its object keys or on its
   layout.

Two passages of the snapshot speak of the first error. They stand, and "first" in them
means the first entry of the list:

- Step 2 of the
  [core verifier](../../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/acceptance/verifier.md):
  "select the first error by phase, exact diagnostic and pointer". A negative vector
  still names one code and one pointer.
- Scenario C92 of
  [`scenarios.json`](../../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/acceptance/scenarios.json):
  "Same first diagnostic and executable digest for layout-only change".

## What this does not change

- The diagnostic codes and the table that groups them by phase.
- What one diagnostic holds: a stable code, a JSON pointer, an explanation and an
  optional source range.
- Which inputs are invalid. A source is valid or not as before. Only the number of
  errors reported for an invalid one changes.
- The snapshot. Nothing under `spec/tessora-0.6.1/` is edited. This record is listed
  under "Revisions" in the [specification index](../../spec/README.md). There is no
  contract file and no acceptance vector for the list. They belong to the edition that
  consolidates the revisions, which does not exist yet.

## How the code stands

The `wf/v1` compiler ([`source.go`](../../internal/compiler/source.go)) follows rules
1, 2 and 4, and `tessora validate` and a draft patch in Studio return the list.
`TestEveryBindProblem`, `TestOtherProblemsStop`, `TestProblemLimit` and
`TestProblemLimitKeepsTheStop` in
[`problems_test.go`](../../internal/compiler/problems_test.go) cover them. These
differences remain, and all but the last are older than item 47:

- Its codes are its own five, so the diagnostic of rule 4 is `LIMIT_EXCEEDED`. It gives
  no source range.
- Its order is its own: nodes by ID, or along the flow for a graph without extensions,
  and fields by name. It is fixed for a source, but it is not the order of rule 3.
- Two errors that concern a node's bindings are reported at the whole `bind`, not at a
  field, and end the check under rule 2: a control step with the wrong edges, and a
  `wait` or `human` node of a typed flow without `caseId` and `revision`.
- Publishing a release answers with one code.
- `internal/dataflow`, the isolated authoring code of the specification line, returns
  one error. It is to be retired and was not changed.

[Implementation status](../../docs/implementation-status.md) keeps these under
"Diagnostics of a source".

## To revert

Remove this record and its rows in the specification index and in
[`design/README.md`](../README.md), and set the verdict of "Diagnostics of a source"
back to a difference that the owner decides. No code, database or broker change is
needed, in either direction.

## Not verified

No test compares the compiler's list with rule 3, because its order is not the
specification's. Rule 5 is tested for the compiler where item 47 found that the order
of a map could change the list (`TestPackOrder`, `TestBranchOrder`), not for every
source.
