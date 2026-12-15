# Contributing

Issues and pull requests are welcome.

```bash
go test ./...
go vet ./...
gofmt -l .                            # must print nothing
docker build -t thescriptkid22/vuldeploy .   # then docker compose up -d uses it
```

- The front end in `internal/web/static/` is plain JavaScript with no build
  step, served under a strict Content Security Policy: no inline scripts or
  `style` attributes.
- Docker labels (`vuldeploy.*`) are the source of truth for what is
  deployed. The SQLite database only adds metadata (owners, expiry,
  progress).
- New settings go in `internal/config` (key list, defaults and template).
- Keep the documentation in step with the code: `docs/` for the full
  guides and references, and the `#docs-doc` template in
  `internal/web/static/index.html` for the in-app Docs page.
- Never commit `.env`, `data/` or a Vulhub checkout.

Releases: push a `v*` tag. The Release workflow pushes the image to Docker Hub
(it needs the repository secrets `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN`).
