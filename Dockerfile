# vuldeploy: the web platform and the CLI in one static Go binary.
# It drives the host's Docker through the mounted socket; see
# compose.yaml for the mounts it needs.

FROM golang:1.26-alpine AS build
# hadolint ignore=DL3018
RUN apk add --no-cache git
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# The version is the checked-out tag (or commit), read from .git.
RUN version=$(git describe --tags --always 2>/dev/null || echo dev) \
    && CGO_ENABLED=0 go test ./... \
    && CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags "-s -w -X main.version=${version}" \
       -o /out/vuldeploy ./cmd/vuldeploy

FROM docker:28-cli
LABEL org.opencontainers.image.title="vuldeploy" \
      org.opencontainers.image.description="Deploy Vulhub environments into isolated Docker ranges, with a multi-user web platform" \
      org.opencontainers.image.source="https://github.com/dover247/vuldeploy" \
      org.opencontainers.image.licenses="MIT"
# git: vuldeploy update; bash: shells in 'docker exec'.
# It runs as root: whoever holds the Docker socket is root on the host
# anyway, and this way it needs no docker group ID or directory owners.
# hadolint ignore=DL3018
RUN apk add --no-cache git bash bash-completion tini \
    && git config --system --add safe.directory "*"
COPY --from=build /out/vuldeploy /usr/local/bin/vuldeploy
RUN vuldeploy completion bash > /usr/share/bash-completion/completions/vuldeploy \
    && printf '%s\n' '. /usr/share/bash-completion/bash_completion' > /root/.bashrc \
    && vuldeploy --version

ENV VULDEPLOY_STATE_DIR=/data \
    VULDEPLOY_CONFIG=/data/config.toml
WORKDIR /root
EXPOSE 5600
HEALTHCHECK --interval=30s --timeout=5s --start-period=5m --retries=3 \
    CMD ["wget", "-q", "-O", "/dev/null", "http://127.0.0.1:5600/healthz"]
ENTRYPOINT ["/sbin/tini", "--"]
CMD ["vuldeploy", "serve"]
