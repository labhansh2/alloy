FROM golang:1.25.8-bookworm AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -o /bin/alpha-smoke ./examples/alpha/smoke && \
    CGO_ENABLED=0 go build -o /out/ \
        ./examples/alpha/nodes/event-publisher-node \
        ./examples/alpha/nodes/event-subscriber-node \
        ./examples/alpha/nodes/opencode-relay-node

FROM python:3.13-slim-bookworm AS server
COPY --from=build /bin/alpha-smoke /bin/alpha-smoke
COPY examples/alpha/smoke/fixture.py /fixture.py
USER 1000:1000
ENTRYPOINT ["python3", "/fixture.py"]

FROM alpine:3.23 AS events
COPY --from=build /out/event-publisher-node /out/event-subscriber-node /usr/local/bin/
USER 1000:1000

FROM node:22-bookworm-slim AS typescript
WORKDIR /src
COPY package.json pnpm-lock.yaml ./
RUN corepack enable && pnpm install --frozen-lockfile
COPY sdk/typescript/package.json sdk/typescript/tsconfig.json ./sdk/typescript/
COPY sdk/typescript/src ./sdk/typescript/src
RUN pnpm sdk:build

FROM node:22-bookworm-slim AS codex
COPY --from=typescript /src/sdk/typescript/dist /sdk/typescript/dist
COPY sdk/typescript/package.json /sdk/typescript/package.json
COPY examples/alpha/nodes/codex-relay-node/entrypoint.sh /usr/local/bin/codex-relay-node
RUN chmod +x /usr/local/bin/codex-relay-node
WORKDIR /nodes/mcp-call-codex-node
COPY examples/alpha/nodes/mcp-call-codex-node/package.json examples/alpha/nodes/mcp-call-codex-node/pnpm-lock.yaml examples/alpha/nodes/mcp-call-codex-node/run.mjs ./
RUN corepack enable && pnpm install --frozen-lockfile
WORKDIR /nodes/codex-relay-node
COPY examples/alpha/nodes/codex-relay-node/run.mjs examples/alpha/nodes/codex-relay-node/relay.mjs ./
COPY examples/alpha/containers/entrypoint.sh /usr/local/bin/alpha-entrypoint
USER node
ENTRYPOINT ["/usr/local/bin/alpha-entrypoint"]
CMD ["codex-relay-node"]

FROM debian:bookworm-slim AS opencode
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl ripgrep && rm -rf /var/lib/apt/lists/*
RUN case "$(dpkg --print-architecture)" in \
        arm64) asset=arm64; sha=c1682057f0815cb2abdd6e00305f1146ebaf1c167f0335cdb74ddc80008120e7 ;; \
        amd64) asset=x64-baseline; sha=89a6cee227b54bc011179c528a5e63176032462b1a5e21723b6164966e ;; \
        *) echo "OpenCode smoke supports arm64 and amd64" >&2; exit 1 ;; \
    esac && \
    curl --fail --silent --show-error --location "https://opencode.ai/files/bin/2.2.7/opencode-linux-${asset}.tar.gz" -o /tmp/opencode.tar.gz && \
    echo "$sha  /tmp/opencode.tar.gz" | sha256sum -c - && \
    tar -xzf /tmp/opencode.tar.gz -C /usr/local/bin opencode && rm /tmp/opencode.tar.gz
COPY --from=build /out/opencode-relay-node /usr/local/bin/
COPY examples/alpha/containers/entrypoint.sh /usr/local/bin/alpha-entrypoint
USER 1000:1000
ENTRYPOINT ["/usr/local/bin/alpha-entrypoint"]
CMD ["opencode-relay-node"]
