# Docker phase (odd/tasks/docker-phase.md D3): static binary on distroless, non-root, read-only.
# Not built on the development laptop (no Docker, protocol §3.0).
FROM golang:1.27.4-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/Trysac/l04-ref-api-go-gin/internal/api.Version=${VERSION}" -o /out/aforo ./cmd/aforo

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/aforo /aforo
USER nonroot:nonroot
EXPOSE 8080
ENV AFORO_ADDR=0.0.0.0 AFORO_PORT=8080
ENTRYPOINT ["/aforo"]
