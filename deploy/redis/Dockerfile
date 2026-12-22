# Redis of the compose stack (ADR 0010): the official 8.6.10 Alpine image, pinned by tag and
# digest, with the Alpine fixes published after it was built (docs/security-notes.md).
FROM redis:8.6.10-alpine3.23@sha256:5624857f9a20b7d187dcf8d14b2aa7a5e4bf853ffb8658ceb83b6dfa74d6ab22
RUN apk upgrade --no-cache
USER redis
# Alive when it answers; NOAUTH is an answer too (compose sets requirepass).
HEALTHCHECK --interval=5s --timeout=3s --start-period=10s --retries=3 CMD ["sh", "-c", "redis-cli ping | grep -qE 'PONG|NOAUTH'"]
