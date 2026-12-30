# Historical record only

# 0.3.2 review disposition

R-01 through R-13 and V31-S1 through V31-S5 preserve the reviewers’ identifiers. V31-N1 labels the additional note on route-specific errors. All are design decisions pending engineering evidence. R-04 resolves ambiguous keys by node identity. R-06 grants owner-only readback without assuming every INSERT requires SELECT. R-10 retains the provider-neutral contract.

| Finding | Owner ticket | Decision | Oracle |
|---|---|---|---|
| R-01 | F06 | Signed result capability | C27 |
| R-02 | F08 | Reconcile and retry commands | C28 |
| R-03 | F06 | Worker authorization header | C29 |
| R-04 | F03 | Node-keyed dependency maps | C30 |
| R-05 | F11 | Attempt data integrity | C31 |
| R-06 | F11 | Owner-scoped issuer reads | C32 |
| R-07 | F10 | Named OpenAPI components | C33 |
| R-08 | F11 | Time and DDL bounds | C34 |
| R-09 | F11 | Role separation and live fencing | C35 |
| R-10 | F04 | Provider-neutral identity | C36 |
| R-11 | F03 | Generic schema and locked policy | C37 |
| R-12 | F06 | Standalone signed task grant | C38 |
| R-13 | F06 | Trace context | C39 |
| V31-S1 | F08 | Independent manual resolution | C40 |
| V31-S2 | F05 | Canonical policy document | C41 |
| V31-S3 | F11 | Initial state guard | C42 |
| V31-S4 | F12 | Diagnostic precedence | C43 |
| V31-S5 | F11 | Permanent grant history | C44 |
| V31-N1 | F10 | Operation-specific errors | C45 |
