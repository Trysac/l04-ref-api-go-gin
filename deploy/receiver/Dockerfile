# The suite's webhook receiver (profile full): the official Python 3.13.18 Alpine image, pinned by
# tag and digest, with the Alpine fixes published after it was built. The receiver uses the
# standard library only, so pip and setuptools (and the packages pip vendors) are removed.
FROM python:3.13.18-alpine3.25@sha256:2dafa4c95926379dcc636436837cce19e084c7c42cf65f141e011529febca06e
RUN apk upgrade --no-cache && python -m pip uninstall -y pip setuptools wheel 2>/dev/null; python -m pip --version 2>/dev/null; true
USER nobody
# Alive when the receiver accepts connections on the port compose gives it.
HEALTHCHECK --interval=5s --timeout=3s --start-period=5s --retries=3 CMD ["python", "-c", "import socket; socket.create_connection(('127.0.0.1', 29101), 2)"]
