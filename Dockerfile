FROM python:3.12-slim-bookworm AS py312

FROM golang:1.23-bookworm

ENV DEBIAN_FRONTEND=noninteractive \
    GOPROXY=off \
    GOSUMDB=off \
    CGO_ENABLED=1 \
    PYTHONUNBUFFERED=1 \
    PYTHONDONTWRITEBYTECODE=1 \
    QUIC_WORKSPACE=/workspace/quicmini

# Copy Python 3.12 runtime cleanly from bookworm-matched python:3.12-slim-bookworm.
COPY --from=py312 /usr/local/bin/python3.12 /usr/local/bin/python3.12
COPY --from=py312 /usr/local/bin/python3.12-config /usr/local/bin/python3.12-config
COPY --from=py312 /usr/local/bin/pip3.12 /usr/local/bin/pip3.12
COPY --from=py312 /usr/local/lib/libpython3.12.so.1.0 /usr/local/lib/libpython3.12.so.1.0
COPY --from=py312 /usr/local/lib/libpython3.so /usr/local/lib/libpython3.so
COPY --from=py312 /usr/local/lib/python3.12 /usr/local/lib/python3.12
COPY --from=py312 /usr/local/include/python3.12 /usr/local/include/python3.12

RUN ln -sf /usr/local/lib/libpython3.12.so.1.0 /usr/local/lib/libpython3.12.so && \
    ln -sf /usr/local/bin/python3.12 /usr/local/bin/python3 && \
    ln -sf /usr/local/bin/python3.12 /usr/local/bin/python && \
    ln -sf /usr/local/bin/pip3.12 /usr/local/bin/pip3 && \
    ln -sf /usr/local/bin/pip3.12 /usr/local/bin/pip && \
    ldconfig

# Install pre-downloaded offline Python wheels (pytest==8.3.4, ruff==0.8.4) with zero network.
COPY wheels /tmp/wheels
RUN python3.12 -m pip install --no-cache-dir --no-index --find-links=/tmp/wheels \
    pytest==8.3.4 ruff==0.8.4 && \
    rm -rf /tmp/wheels

WORKDIR /workspace/quicmini

# Copy pure-stdlib Go 1.23 baseline workspace.
COPY environment/quicmini /workspace/quicmini

# Initialize a clean local git baseline inside the container for diff-scope inspection.
RUN git init -q && \
    git config user.name "SaffronCode" && \
    git config user.email "saffroncode@users.noreply.local" && \
    git add -A && \
    git commit -q -m "baseline: quicmini initial state"

# Pre-warm offline Go -race build cache and validate baseline formatting/vetting.
RUN test -z "$(gofmt -l .)" && \
    go vet ./... && \
    go test -race -c . && \
    rm -f quicmini.test

CMD ["/bin/bash"]
