# syntax=docker/dockerfile:1
# One image for serve, worker, migrate, seed and the pki/contracts tools.
ARG GO_VERSION=1.25
FROM golang:${GO_VERSION}-bookworm AS devtools
RUN apt-get update && apt-get install -y --no-install-recommends libxml2-dev pkg-config && rm -rf /var/lib/apt/lists/*
WORKDIR /src

FROM devtools AS builder
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=1 go build -trimpath -o /out/pias-sim ./cmd/pias-sim \
 && CGO_ENABLED=1 go build -trimpath -o /out/piasctl ./cmd/piasctl

# Interfata operatorului (React + TypeScript), construita static si servita de procesul administrativ.
FROM node:22-bookworm-slim AS web
WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/tsconfig.json web/vite.config.ts web/playwright.config.ts web/index.html ./
COPY web/src ./src
COPY web/e2e ./e2e
RUN npx tsc --noEmit && npx vite build

FROM debian:bookworm-slim AS runtime
RUN apt-get update && apt-get install -y --no-install-recommends libxml2 ca-certificates && rm -rf /var/lib/apt/lists/* \
 && useradd --system --uid 10001 --home-dir /nonexistent --shell /usr/sbin/nologin pias \
 && mkdir -p /run/pias-pki /opt/pias && chown 10001:10001 /run/pias-pki && chmod 700 /run/pias-pki
COPY --from=builder /out/pias-sim /out/piasctl /usr/local/bin/
COPY contracts/manifest.lock contracts/compatibility.yaml /opt/pias/contracts/
COPY contracts/sources/wsdl /opt/pias/contracts/sources/wsdl
COPY contracts/sources/xsd /opt/pias/contracts/sources/xsd
COPY contracts/sources/pdf /opt/pias/contracts/sources/pdf
COPY contracts/sources/LICENSE /opt/pias/contracts/sources/LICENSE
COPY --from=web /web/dist /opt/pias/web
COPY rules /opt/pias/rules
COPY fixtures /opt/pias/fixtures
USER 10001:10001
ENV PIAS_CONTRACTS_DIR=/opt/pias/contracts PIAS_RULES_DIR=/opt/pias/rules PIAS_FIXTURES_DIR=/opt/pias/fixtures PIAS_WEB_DIR=/opt/pias/web PIAS_KEY_DIR=/run/pias-pki
ENTRYPOINT ["pias-sim"]
CMD ["serve"]
