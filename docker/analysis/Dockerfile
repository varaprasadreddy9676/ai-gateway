# Opt-in analysis runtime: the gateway's agent image plus a pinned data-analysis toolchain.
# Build with docker/analysis/build.sh, which prints the digest-pinned reference to put in GW_ANALYSIS_IMAGE.
ARG BASE_IMAGE
FROM ${BASE_IMAGE}
USER root
RUN apt-get update && apt-get install -y --no-install-recommends python3 python3-venv python3-pip \
    && rm -rf /var/lib/apt/lists/*
COPY requirements.lock /tmp/requirements.lock
# --require-hashes makes the package set exactly what the lock file says
RUN python3 -m venv /opt/analysis && /opt/analysis/bin/pip install --no-cache-dir --require-hashes -r /tmp/requirements.lock
ENV PATH=/opt/analysis/bin:$PATH PYTHONHASHSEED=0 PYTHONDONTWRITEBYTECODE=1
USER 1000:1000
