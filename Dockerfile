# vuldeploy: the web platform and the CLI in one static Go binary.
# It drives the host's Docker through the mounted socket; see
# compose.yaml for the mounts it needs.

# Cross-compiles on the build machine, so multi-arch builds need no emulation.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/vuldeploy ./cmd/vuldeploy

FROM docker:28-cli
LABEL org.opencontainers.image.title="vuldeploy" \
      org.opencontainers.image.description="Deploy Vulhub environments into isolated Docker ranges, with a multi-user web platform" \
      org.opencontainers.image.source="https://github.com/dover247/vuldeploy" \
      org.opencontainers.image.licenses="MIT"
# git: vuldeploy update; bash: shells in 'docker exec'.
# It runs as root: whoever holds the Docker socket is root on the host anyway.
# hadolint ignore=DL3018
RUN apk add --no-cache git bash bash-completion tini \
    && git config --system --add safe.directory "*"
COPY --from=build /out/vuldeploy /usr/local/bin/vuldeploy
RUN vuldeploy completion bash > /usr/share/bash-completion/completions/vuldeploy \
    && printf '%s\n' '. /usr/share/bash-completion/bash_completion' > /root/.bashrc

# Everything lives in /data: users, progress, settings and the Vulhub
# checkout (cloned on the first start). Labs' bind mounts into it are
# translated to the volume's path on the host.
ENV VULDEPLOY_STATE_DIR=/data \
    VULDEPLOY_CONFIG=/data/config.toml \
    VULDEPLOY_VULHUB_DIR=/data/vulhub
VOLUME /data
WORKDIR /root
EXPOSE 5600 5601
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
    CMD ["wget", "-q", "-O", "/dev/null", "http://127.0.0.1:5600/healthz"]
ENTRYPOINT ["/sbin/tini", "--"]
CMD ["vuldeploy", "serve"]
