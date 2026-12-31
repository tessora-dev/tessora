FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY sdk sdk
COPY internal internal
COPY contracts contracts
COPY examples examples
RUN --mount=type=tmpfs,target=/tmp GOCACHE=/tmp/go-cache CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /bin/ ./cmd/control ./cmd/demo ./cmd/runtime ./cmd/server ./cmd/worker

FROM scratch AS worker
COPY --from=build /bin/worker /worker-bin
USER 65532
ENTRYPOINT ["/worker-bin"]

# The Runtime sidecar of a worker pod. The image has no shell, so the pod's
# probes run the binary itself: `/runtime live` and `/runtime ready`. Mount a
# directory shared with the worker at /var/run/tessora for the token, and one
# of the sidecar's own at /var/lib/tessora/spool for results on their way.
FROM scratch AS runtime
COPY --from=build /bin/runtime /runtime
USER 65532
ENTRYPOINT ["/runtime"]

FROM scratch AS control
# Public roots, for an OIDC issuer that is not behind a private authority.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /bin/control /control
COPY --from=build /bin/demo /demo
COPY examples/fork.yaml /fork.yaml
COPY migrations/0[1-9]?_*.sql /migrations/
USER 65532
ENTRYPOINT ["/control"]

FROM scratch AS server
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /bin/server /server-bin
COPY --from=build /bin/demo /demo
COPY examples/fork.yaml /fork.yaml
ENTRYPOINT ["/server-bin"]
