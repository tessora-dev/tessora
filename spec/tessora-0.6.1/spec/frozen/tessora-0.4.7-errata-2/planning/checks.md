# Release preparation evidence for 0.4.7 Errata 1

## Checked offline

- Parsed the four core and two optional application OpenAPI descriptions, checked local.proto was byte-identical to the previously compiled baseline and compared core route error lists and the authority matrix.
- Checked 102 standalone core JSON Schemas with positive controls, the additional publication bindings, 24 active negative inputs at the structural layer and 37 isolated legacy negative classifications. Verified detached test signatures and the two deliberate key-purpose substitutions. Recomputed current release, protocol, extension, grant, operation and approval relationships.
- Checked 19 history arrays with 372 event rows for shape, unique event IDs, sequence, release and input digests, allowed run and task transitions and consecutive imported effect versions. Verified the graph of declared dependencies is acyclic and checked its referenced files.
- Applied the seven core SQL scripts in a PGlite transaction using role switches. The former standalone probes still passed. A new scoped batch probe used 5,001 eligible heartbeat keys behind a held renewal. The documented statement deleted 5,000, then 1, then 0. The issuer insertion of a hold on nosuchcase failed with 23503. The effect role inserted a lookup slot and the reconciliation role was denied INSERT with 42501. The protected renewal remained and reading the response column was refused. The optional payment script was applied separately after the core probes.
- Checked the 36 expanded component pairs, all 24 registry phase memberships, the original catalog and schema pins, all 18 unchanged schedule and history pairs and the combined loss oracle. PGlite accepted sequential slots 1–3 and refused duplicate, gap, fourth slot, wrong run, altered opening, premature and expired requests. Exact millisecond bounds are model checks. No simultaneous connections were exercised.
- Checked archive membership and SHA256SUMS. The package has no production signature.

## Evidence outstanding

These are preparation checks performed with temporary tools outside the deliverable. A native compiler, independent reducer, provider call counter, live NATS issuer and broker, seven independent PostgreSQL logins, concurrent failure injection, UTC partition repair and sustained load tests remain open. A structural pass does not certify all contextual rejection reasons. The credential availability budget is a design target. Do not infer measured availability or release authorization. No implementation or executable verifier is distributed.


The 19 schedules, synthetic observations and 21 change mappings are preparation inputs. No real worker, network or provider call was made. The independent 0.4.7 report is prior evidence only.
