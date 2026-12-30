FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY sdk sdk
COPY internal internal
COPY contracts contracts
COPY examples examples
RUN --mount=type=tmpfs,target=/tmp GOCACHE=/tmp/go-cache CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /bin/ ./cmd/control ./cmd/demo ./cmd/server ./cmd/worker

FROM scratch AS worker
COPY --from=build /bin/worker /worker-bin
USER 65532
ENTRYPOINT ["/worker-bin"]

FROM scratch AS control
COPY --from=build /bin/control /control
COPY --from=build /bin/demo /demo
COPY examples/fork.yaml /fork.yaml
COPY migrations/010_operations.sql migrations/011_links.sql migrations/012_reader_retry.sql migrations/013_workflow_versions.sql migrations/014_pack_lifecycle.sql migrations/015_reliability.sql migrations/016_sweep_cleanup.sql migrations/017_retry_policy.sql migrations/018_incident_review.sql migrations/019_effect_series.sql migrations/020_effect_approval.sql migrations/021_pack_permit.sql migrations/022_pack_publisher.sql migrations/023_triggers.sql migrations/024_trigger_events.sql migrations/025_trigger_governance.sql migrations/026_distributed.sql migrations/027_handoff.sql migrations/028_dataflow.sql migrations/029_chain.sql migrations/030_dense.sql migrations/031_live.sql migrations/032_closed.sql migrations/033_upgrade.sql migrations/034_auto_upgrade.sql migrations/035_traffic.sql /migrations/
USER 65532
ENTRYPOINT ["/control"]

FROM scratch AS server
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /bin/server /server-bin
COPY --from=build /bin/demo /demo
COPY examples/fork.yaml /fork.yaml
ENTRYPOINT ["/server-bin"]
