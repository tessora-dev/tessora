# Example applications

Tessora supplies scoped execution, durable history, task authorization, delivery and recovery. An application chooses its actors, decision thresholds, providers and domain records. The kernel can execute the [pure fork](fork.yaml) without any of the applications below.

|Example|What it owns|
|---|---|
|[Maintenance](maintenance/pack/inspection.yaml)|A locked defect inspection decision and Studio checklist. See [Domain packs](../design/domain-packs.md) for selection and extension.|
|[Procurement](procurement/scenario.md)|[Application policy](procurement/policy.md), [service contracts](procurement/services.md), intake graph, sealed bids, comparison, award thresholds, invoice matching and payment evidence. The [workflow](procurement.yaml), [case](case.json) and [decision data](award.json) keep their original paths.|
|[ERP simulator](erp/fixture.go)|Implements the [procurement provider interface](procurement/provider.go) using an independent append-only lab ledger. One immutable operation key identifies each attempted write. A missing response requires lookup.|
|[Shipment](shipment/handler.go)|An authenticated, signed signal source. The example binds a delivery to its purchase order. [Shipment workflow](shipment.yaml).|
|[NewChat](newchat/README.md)|A task-card adapter enabled with `TESSORA_CHAT_ADAPTER=newchat`. Current membership, version checks and human signatures remain with the authorized task service.|
|[Local count](localcount/main.go)|Disposable two-call concurrency probe for the private HTTP and gRPC ports.|
|[Keyed provider](keyedprovider/main.go)|Local provider process that persists a write, loses its reply and supports lookup. The [Wave C harness](../design/phase3/Execution.md) runs both probes with empty environments.|
|[Python agent](procurement/agent.py)|Synthetic warranty review and bid comparison. The handler proposes actions. The service validates proposals and denies unauthorized effects.|

Run from the repository root with the prerequisites in [the verification record](../design/phase2/W09.md).

```sh
go test -race ./examples/...
python3 -B -m unittest discover -s sdk/python -v
tests/integration.sh -v
```

The legacy lab server wires the example implementations at existing endpoints. Its store retains the existing transaction boundaries, SQL projections and approval checks for previously persisted data. The sample ERP never receives live credentials. Do not attach the example ledger to a production account. The shadow harness uses a separate database and exercises a pure workflow with no ERP dependency.
