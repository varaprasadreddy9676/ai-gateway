FROM node:22-bookworm-slim@sha256:bb1bfa8eeb0ecbb463fc52f1b689d147b73f53cc57ab6cf0d22eb27504e27070

ARG AGY_VERSION=1.5.27
ENV AGY_CLI_DISABLE_AUTO_UPDATE=true

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl git \
    && rm -rf /var/lib/apt/lists/* \
    && npm install --global --omit=dev \
      @openai/codex@0.172.0 \
      @anthropic-ai/claude-code@2.1.337 \
    && case "$(dpkg --print-architecture)" in \
      amd64) agy_path="linux-x64/cli_linux_x64.tar.gz"; agy_sha512="10e4b681c388e020d56f25e07c1838d5dee2a23a57b2cd36bc354c02a58d212b6cbc3b0b7e713c8acd697ac1e74317abbd60aeebb6351ae21c3a158c7ecef8be" ;; \
      arm64) agy_path="linux-arm/cli_linux_arm64.tar.gz"; agy_sha512="a3fd0c0844122e9c49471dca97064a34767291243466465be87ade0a258c2f3f36b206b3d0b3c4d281464a8541f56f8675c179952bb258b75d018b95e4d2bf23" ;; \
      *) echo "Unsupported architecture: $(dpkg --print-architecture)" >&2; exit 1 ;; \
    esac \
    && mkdir -p /opt/agy \
    && curl -fsSL "https://storage.googleapis.com/antigravity-public/antigravity-cli/${AGY_VERSION}-6126849739325440/${agy_path}" -o /tmp/agy.tar.gz \
    && echo "${agy_sha512}  /tmp/agy.tar.gz" | sha512sum --check --status \
    && tar -xzf /tmp/agy.tar.gz -C /opt/agy antigravity \
    && install -m 0755 /opt/agy/antigravity /usr/local/bin/agy \
    && rm -rf /tmp/agy.tar.gz /opt/agy \
    && userdel --remove node \
    && useradd --uid 1000 --create-home --home-dir /home/agent --shell /bin/bash agent

USER agent
WORKDIR /home/agent

# The runner supplies the command; no entrypoint is defined.
ENTRYPOINT []
