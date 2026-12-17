# Docker phase (odd/tasks/docker-phase.md D3): static binary on distroless, non-root, read-only.
# Images pinned by tag and digest (docs/docker-phase.md).
FROM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/Trysac/l04-ref-api-go-gin/internal/api.Version=${VERSION}" -o /out/aforo ./cmd/aforo

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/aforo /aforo
USER nonroot:nonroot
EXPOSE 8080
ENV AFORO_ADDR=0.0.0.0 AFORO_PORT=8080
ENTRYPOINT ["/aforo"]
