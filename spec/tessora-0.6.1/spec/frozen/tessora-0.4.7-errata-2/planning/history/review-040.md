# Historical record only

# 0.4.0 review disposition and evidence gates

V40-A01 through A15 preserve the numbering of Tessora v0.4.0 independent review. V40-B01 through B14 preserve the numbering of the architecture review. The two internal decisions extend the shared retry and recovery rules. These are 29 source entries with overlaps. B14 confirms the edition boundary. The verifier and renewal comparison are specified for future engineering. No implementation evidence is implied.

| Source | Ticket | Contract decision | Case | Required observation |
|---|---|---|---|---|
| V40-A01 | K02 | Atomic start | C78 | Both claim orders pass, late edge fails at seq 3 |
| V40-A02 | K02 | Failure vocabulary | C79 | invalid_input, retry_exhausted, success and success respectively |
| V40-A03 | F12 | Repeatable verifier contract | C80 | Semantic phase fails with run and seq |
| V40-A04 | K04 | Priority | C81 | Rank 7 wins before rank 6 |
| V40-A05 | K03 | Consumer discovery | C82 | Exact original name accepted and altered mapping refused |
| V40-A06 | K02 | Controller authority | C83 | Provision succeeds and task mutation denied |
| V40-A07 | K04 | Scope discovery | C84 | Next full round sees assigned scope only and commits audit |
| V40-A08 | K03 | Lease contention gate | C85 | Record p99 below 5 seconds and zero false expiries to pass steady state |
| V40-A09 | K05 | Test-only trust | C86 | Test verifies, production denies before writes |
| V40-A10 | K01 | Pinned defaults | C87 | Effective 8 then publication refused |
| V40-A11 | F06 | Portable header | C88 | Only 1 and 6144 legal for valid characters |
| V40-A12 | K02 | Incident CAS | C89 | Only v2 claim and v3 resolution persist |
| V40-A13 | K05 | Incident visibility | C90 | Two plus one then 404 on hidden detail |
| V40-A14 | F12 | Positive controls | C91 | 57 pass then coverage fails |
| V40-A15 | K01 | Diagnostic and layout order | C92 | Same first diagnostic and executable digest for layout-only change |
| V40-B01 | K03 | Scoped maintenance | C93 | No unassigned scan, authorized pending work resumes |
| V40-B02 | K04 | Producer origin | C94 | First two valid, latter two denied |
| V40-B03 | K03 | Gateway errors | C95 | 409 ticket_expired then 503 dependency_unavailable, both traceable |
| V40-B04 | K04 | Hold lifetime | C96 | Execution released on close and provider once at 60 |
| V40-B05 | K01 | Policy source binding | C97 | Digest mismatch blocks publication before run |
| V40-B06 | K03 | Dispatch revision | C98 | 409 deployment_changed, one release and one fresh dispatch |
| V40-B07 | K03 | Session errors | C99 | sequence_conflict, session_draining, session_expired |
| V40-B08 | K02 | Namespace event identity | C100 | Unique constraint rejects second ID |
| V40-B09 | K03 | Renewal benchmark | C101 | Record both profiles, no stale promotion |
| V40-B10 | K01 | Authoring inputs | C102 | Each invalid mutation independently rejected |
| V40-B11 | K04 | Lock and recovery order | C103 | Canonical locks, recover latest round by scoped index |
| V40-B12 | K05 | Lost confirmed reply | C104 | One submission, no stale output, audited recovery |
| V40-B13 | F12 | Contract precedence | C105 | One active policy, 0.4.1 interpreter only |
| V40-B14 | K01 | Scope confirmation | C106 | Reject before mutation and keep future profiles gated |
| Tessora-041 | K02 | Retry timing | C107 | Delays 1,2,60 seconds and deadline_exceeded at equality |
| Tessora-041 | K05 | Recovery allowance | C108 | At most one additional claim across incidents |
