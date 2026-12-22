# Edge of the compose stack (ADR 0010): the official HAProxy 3.2 LTS image, pinned by tag and
# digest, with the Alpine fixes published after it was built (docs/security-notes.md).
FROM haproxy:3.2.29-alpine3.25@sha256:b0277d2d1dd31051fc74fe5f81b3ed1c9df10046b43a5ec3cf7eb3ce1e7a7d62
USER root
RUN apk upgrade --no-cache
USER haproxy
COPY haproxy.cfg /usr/local/etc/haproxy/haproxy.cfg
# Alive when its loopback-only health frontend answers (haproxy.cfg); the replicas have their own checks.
HEALTHCHECK --interval=5s --timeout=3s --start-period=5s --retries=3 CMD ["wget", "-q", "-O", "/dev/null", "http://127.0.0.1:8405/healthz"]
