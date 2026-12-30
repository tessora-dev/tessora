# References and interpretation

> **Status · Baseline · 0.1 baseline for `wf/v1`.** Target design: [compatibility](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/compatibility.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

These sources explain design influences. Their behavior stays version-specific. The v1 contracts and acceptance examples define the native platform.

## Process and decisions
- [OMG BPMN 2.0.2](https://www.omg.org/spec/BPMN/2.0.2) and [DMN 1.6](https://www.omg.org/spec/DMN/1.6) provide the terminology for activities, events and decision tables.
- [Camunda user tasks](https://docs.camunda.io/docs/components/modeler/bpmn/user-tasks/) and [8.9 authorizations](https://docs.camunda.io/docs/8.9/components/concepts/access-control/authorizations/) explain the interaction between assignment and process-wide permissions.
- [Camunda variable scopes](https://docs.camunda.io/docs/components/concepts/variables/) and [job workers](https://docs.camunda.io/docs/components/concepts/job-workers/) inform branch isolation and duplicate delivery tests.
- [Flowable user tasks](https://documentation.flowable.com/latest/reactmodel/bpmn/reference/user-task) and [DMN introduction](https://www.flowable.com/open-source/docs/dmn/ch06-DMN-Introduction) inform assignment and expression portability.

## Contracts, identity and runtime
- [JSON Schema validation](https://json-schema.org/draft/2020-12/json-schema-validation) and [annotations](https://json-schema.org/understanding-json-schema/reference/annotations) distinguish constraints from default values.
- [NATS JetStream](https://docs.nats.io/concepts/jetstream) and [account isolation](https://docs.nats.io/learn/security/accounts-and-multitenancy) inform transport and trust boundaries.
- [OWASP transaction authorization](https://cheatsheetseries.owasp.org/cheatsheets/Transaction_Authorization_Cheat_Sheet.html) informs evidence binding and final checks.
- [n8n queue mode](https://docs.n8n.io/hosting/scaling/queue-mode/) informs import diagnostics for differing execution granularity.
- [Kubernetes quota](https://kubernetes.io/docs/concepts/policy/resource-quotas/), [KEDA JetStream](https://keda.sh/docs/2.21/scalers/nats-jetstream/) and [OpenTelemetry messaging](https://opentelemetry.io/docs/specs/semconv/messaging/messaging-spans/) inform operations.
