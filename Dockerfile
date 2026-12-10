# vuldeploy: the web platform and the CLI in one static Go binary.
# It drives the host's Docker through the mounted socket; see
# compose.yaml for the mounts it needs.

FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go test ./... \
    && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
       -o /out/vuldeploy ./cmd/vuldeploy

FROM docker:28-cli
LABEL org.opencontainers.image.title="vuldeploy" \
      org.opencontainers.image.description="Deploy Vulhub environments into isolated Docker ranges, with a multi-user web platform" \
      org.opencontainers.image.source="https://github.com/dover247/vuldeploy" \
      org.opencontainers.image.licenses="MIT"
# git: vuldeploy update; bash: shells in 'docker exec'.
# hadolint ignore=DL3018
RUN apk add --no-cache git bash bash-completion tini \
    && adduser -D -u 1000 -h /home/vuldeploy vuldeploy \
    && git config --system --add safe.directory "*"
COPY --from=build /out/vuldeploy /usr/local/bin/vuldeploy
RUN vuldeploy completion bash > /usr/share/bash-completion/completions/vuldeploy \
    && printf '%s\n' '. /usr/share/bash-completion/bash_completion' > /home/vuldeploy/.bashrc \
    && chown vuldeploy:vuldeploy /home/vuldeploy/.bashrc \
    && vuldeploy --version

ENV VULDEPLOY_STATE_DIR=/data \
    VULDEPLOY_CONFIG=/data/config.toml
USER 1000:1000
WORKDIR /home/vuldeploy
EXPOSE 5600
HEALTHCHECK --interval=30s --timeout=5s --start-period=5m --retries=3 \
    CMD ["wget", "-q", "-O", "/dev/null", "http://127.0.0.1:5600/healthz"]
ENTRYPOINT ["/sbin/tini", "--"]
CMD ["vuldeploy", "serve"]
