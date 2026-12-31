# B05 fixture agents

This example requires the procurement domain pack. Set `TESSORA_DOMAIN_PACK=procurement` on the lab server and CLI. See [Domain packs](domain-packs.md) for compatibility and setup.

Run from the checkout root with Python 3, Go and Docker.

```sh
python3 -B -m unittest discover -s sdk/python
tests/integration.sh -v -run '^Test(T2[6789]|BudgetRace|ExpiredModelRetainsHold|AgentTrust)$'
```

The integration harness starts isolated storage and messaging services. T29 uses synthetic authenticated users, the Python simulator, sealed fixture bids and the file-backed ERP. It exercises the native case service, the compiled intake review and the purchase service. The M1 CLI still rejects the full procurement YAML.

## Worker boundary

For a development server, apply migrations through 008, configure OIDC and object storage in the scheduler's acme/lab scope and set TESSORA_FIXTURE_ERP_DIR as for B04. The default M1 Compose stack leaves this path disabled. Provisioning creates separate agent1 and agent2 secrets. Each agent has a sidecar: `runtime -agent agent1 -lab-broker URL -lab-session FILE`, where the file holds only that agent's secret, which is its broker password. The worker gets no secret of the broker or of the server. Give it TESSORA_NAMESPACE=lab, and TESSORA_RUNTIME and TESSORA_RUNTIME_TOKEN when the sidecar does not use its defaults, `http://127.0.0.1:7410` and `/var/run/tessora/token`. Run `python3 -I sdk/python/tessora.py` from the checkout. TESSORA_ONCE=1 limits it to one poll.

The server verifies the Ed25519 signature and SHA-256 digest of examples/agents.json. The single-slot SDK pins that digest and validates the two fixture schemas. The worker posts to `/v1/agent/claim` and `/v1/agent/complete` on its sidecar, which forwards both to the server over NATS ([contract](runtime-contract.md#agent-workers)). The server consumes JetStream work and returns only the scoped projection. Keep PostgreSQL, JetStream, object storage and ERP access on the server.

## Recovery and approval

Migration 008 stores turns, child intents, reports, reservations and usage under tenant and namespace policies. A model call reserves against the namespace then the case. The fixture allows 100,000 and 10,000 tokens respectively at two micro-USD per token. An expired model lease leaves an incident and the hold in place. A replacement worker can resume a committed report child within the turn deadline. Only the kernel can write the report at its stable child key.

An incomplete review requests correction. For bid comparison, the assigned buyer reads the sealed bids and sealedDigest from the case procurement endpoint and submits an inspect action with the revision, digest and notes in reason. The buyer sees the comparison only after recording the assessment. The approval path checks the report bytes and the matching sealed evidence. Human recommendation, award and payment remain separate authenticated actions.

The simulator supports procurement.review@1.0.0 and procurement.compare@1.0.0 with one same-namespace report.write child. Report objects have separate SQL checkpoints and are outside the general artifact retention sweep.
