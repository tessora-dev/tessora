# Historical record only

# 0.4.3 decision register and gates

G01–G05 denote Grok's scope, executable evidence, greenfield migration, optional connectors and authority concerns. M0-n identifies Muse's historical P0-n. M1-n denotes its numbered P1. V42-01 through V42-10 preserve Gemini's register. H01–H26 are design decisions, not independent defect counts. Contract names without extensions identify JSON Schema files. The historical register remains available.

| ID | Decision | Sources | Ticket | Primary contract | Oracle |
|---|---|---|---|---|---|
| H01 | Identity and token profile | M0-4 | F04 | identity-claims | C133 |
| H02 | Identity binding registry | M0-4 | F04 | identity-binding | C134 |
| H03 | Enrollment and peers | M0-4,G05 | X01 | enrollment | C135 |
| H04 | Trust bundle and key lifecycle | M0-4,G02 | X02 | trust-bundle | C136 |
| H05 | Replay matrix | M0-5 | K02 | replay-matrix.json | C137 |
| H06 | Retention and duplicates | M0-5 | K05 | 004-closure.sql | C138 |
| H07 | Artifact transfer | M0-6 | K03 | gateway.openapi.json | C139 |
| H08 | Storage quota and lifecycle | M0-6 | K03 | upload_sessions | C140 |
| H09 | Assertion binding | M0-2 | B03 | assertion | C141 |
| H10 | Signed decision | M0-3,M1-3 | B02 | signed-approval | C142 |
| H11 | Money and account | M0-1,M1-1,M1-2 | K05 | money, account-record | C143 |
| H12 | Document preimages | M1-4 | K05 | document-preimage | C144 |
| H13 | Type registry | M1-5 | K01 | type-registry | C145 |
| H14 | Feature profiles | M0-3,M1-6 | K01 | feature-profile | C146 |
| H15 | Protocol negotiation | G01 | X02 | protocol-offer, protocol-selection | C147 |
| H16 | Authority and conformance | G05,M1-7,M1-8 | F12 | authority.md | C148 |
| H17 | Database locks | V42-01 | X01 | permission-matrix.tsv | C149 |
| H18 | Distributed time | V42-02 | X02 | time-policy | C150 |
| H19 | Adapter state | V42-03 | X02 | adapter-call | C151 |
| H20 | Command separation | V42-04 | X02 | adapter-call-update, adapter-call-event | C152 |
| H21 | Local errors | V42-05 | X03 | local-error | C153 |
| H22 | Conductor profile | V42-06,G04 | X05 | conductor-sdk-update | C154 |
| H23 | Cancellation evidence | V42-07 | X02 | runtime-cancel | C155 |
| H24 | Minimum delivery | V42-08,G01,G03 | X04 | roadmap.tsv | C156 |
| H25 | JWK standardization | V42-09 | F12 | verification-jwk | C157 |
| H26 | Database invariants | V42-10,G02,M1-9,M1-10 | F11 | 004-closure.sql | C158 |

## Delivery order and unresolved evidence

1. F04, F06, F11 and F12 establish authority, transport, SQL permissions and offline evidence. K01 may proceed within the declared feature set. K02 must demonstrate command serialization and retention under two real logins.
2. K03 requires the complete upload profile and independent verifier evidence. K05 requires signed synthetic authority and the lost-reply test against a fake provider. Simulate ledger success before timeout, delete the transport response and redact its expired command receipt. Replay both original and fresh request keys. Assert one provider submission, one consumption, preserved business identity and no stale promotion.
3. X01–X04 deliver one native private HTTP fork before adding gRPC, load testing and independent deployment. X05 and X06 stay disabled until real client evidence. Record a named accountable person, evidence location, date, result and approved SLO, RTO and RPO for every release gate. Unassigned gates remain open.
4. B02 and B03 require human decision history, directory evidence, a complete procurement fixture and T18/T19. Agents remain disabled until B04. Preserve migration and version reconciliation after the 0.6 baseline. No live payment or production approval follows from this edition.

Muse's secondary issues are covered by TWD-only scope, publisher separation, bounded SLA and quorum, decision audit fields and peer admission. SHA256SUMS covers file integrity. An independent release authority must authenticate the manifest digest before distribution to production. The synthetic key cannot establish release provenance. This candidate has no production signature.
