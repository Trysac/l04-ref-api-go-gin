# PostgreSQL of the compose stack (ADR 0010): the official 18.7 Alpine image, pinned by tag and
# digest, with the Alpine fixes published after it was built. It runs as the postgres user from
# the start, so the entrypoint never needs gosu, whose binary (built with Go 1.24.6) carried the
# image's only Critical and most of its Highs (docs/security-notes.md).
FROM postgres:18.7-alpine3.25@sha256:8b91ad9fee480dd9c050dd82285299bd6922db2a7cf19afb00fdb936ec561ce5
RUN apk upgrade --no-cache && rm -f /usr/local/bin/gosu
USER postgres
# Ready when the server accepts connections (no user or password needed).
HEALTHCHECK --interval=2s --timeout=3s --start-period=30s --retries=30 CMD ["pg_isready", "-h", "127.0.0.1"]
