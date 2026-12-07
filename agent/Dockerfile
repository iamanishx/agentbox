# The agent image: Pi Durable plus the runner. The same image is meant to run
# under Docker for development and under gVisor (runsc) in production.
FROM node:24-bookworm-slim

RUN apt-get update \
  && apt-get install -y --no-install-recommends bash ca-certificates git ripgrep \
  && rm -rf /var/lib/apt/lists/*

WORKDIR /opt/agent
COPY package.json package-lock.json ./
RUN npm ci --omit=dev --ignore-scripts
COPY runner.mjs ./

# /state holds the durable session and must outlive the container.
RUN useradd --create-home --uid 10001 sandbox \
  && mkdir -p /state /workspace && chown sandbox /state /workspace
USER sandbox
WORKDIR /workspace
ENTRYPOINT ["node", "/opt/agent/runner.mjs"]
