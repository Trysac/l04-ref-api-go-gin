# Docker phase (odd/tasks/docker-phase.md D3): static binary on distroless, non-root, read-only.
# Images pinned by tag and digest (docs/docker-phase.md).
FROM golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/Trysac/l04-ref-api-go-gin/internal/api.Version=${VERSION}" -o /out/aforo ./cmd/aforo

# Debian 13 distroless: Trivy finds nothing in it; the Debian 12 one still carried old tzdata and
# ca-certificates (wave 3, docs/security-notes.md).
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /out/aforo /aforo
USER nonroot:nonroot
EXPOSE 8080
ENV AFORO_ADDR=0.0.0.0 AFORO_PORT=8080
# Ready to serve = /readyz answers 200 (database, Redis, outbox worker). No shell or curl in
# distroless: the binary probes itself (`aforo probe`).
HEALTHCHECK --interval=10s --timeout=3s --start-period=30s --start-interval=1s --retries=3 CMD ["/aforo", "probe"]
ENTRYPOINT ["/aforo"]
