# Traces (profile full, ADR 0010): the official Jaeger 2.23.0 image, pinned by tag and digest,
# with the Alpine fixes published after it was built. The Jaeger binary's own Go findings wait
# for a Jaeger release (docs/security-notes.md).
FROM jaegertracing/jaeger:2.23.0@sha256:3823829974ccfc2485d2e48b165579091f32295022ae80ca49704e2f4834116e
USER root
RUN apk upgrade --no-cache
USER 10001:10001
# Jaeger 2's health check extension (default configuration, port 13133).
HEALTHCHECK --interval=5s --timeout=3s --start-period=10s --retries=3 CMD ["wget", "-q", "-O", "/dev/null", "http://127.0.0.1:13133/status"]
