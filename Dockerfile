# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM node:26.15.1-slim AS web-build
WORKDIR /src/web
RUN --mount=type=cache,id=npm-global,target=/root/.npm npm install -g pnpm@12.30.1
RUN --mount=type=bind,source=web/package.json,target=package.json \
    --mount=type=bind,source=web/pnpm-lock.yaml,target=pnpm-lock.yaml \
    --mount=type=bind,source=web/pnpm-workspace.yaml,target=pnpm-workspace.yaml \
    --mount=type=cache,id=pnpm-store,target=/root/.local/share/pnpm/store \
    pnpm install --frozen-lockfile
COPY --link web/ .
RUN pnpm test:tokens && pnpm test:i18n && pnpm check && pnpm build

FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm AS go-build
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
RUN --mount=type=bind,source=go.mod,target=go.mod \
    --mount=type=bind,source=go.sum,target=go.sum \
    --mount=type=cache,id=gomod,target=/go/pkg/mod \
    go mod download
COPY --link go.mod go.sum ./
COPY --link cmd/ ./cmd/
COPY --link internal/ ./internal/
COPY --link --from=web-build /src/web/dist ./internal/server/webdist
RUN --mount=type=cache,id=gomod,target=/go/pkg/mod \
    --mount=type=cache,id=gobuild,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/vazy ./cmd/vazy && \
    install -d -m 0750 /out/data

FROM gcr.io/distroless/static-debian13:nonroot AS runtime
LABEL org.opencontainers.image.title="Vazy" \
      org.opencontainers.image.description="Virtual Assistant for Zalo — Multi-account Personal Zalo & Official Zalo Bot AI Assistant" \
      org.opencontainers.image.source="https://github.com/zonprox/vazy" \
      org.opencontainers.image.licenses="AGPL-3.0-only"
WORKDIR /app
COPY --link --from=go-build --chown=65532:65532 /out/vazy /vazy
COPY --link --from=go-build --chown=65532:65532 /out/data /data
USER 65532:65532
EXPOSE 8080
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["/vazy", "healthcheck"]
ENTRYPOINT ["/vazy", "serve"]
