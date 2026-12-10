# Contributing

Issues and pull requests are welcome.

```bash
go test ./...            # or ./scripts/go go test ./... without a local Go
go vet ./...
gofmt -l .               # must print nothing
docker compose build     # the image build runs the tests too
```

- The front end in `internal/web/static/` is plain JavaScript with no build
  step, served under a strict Content Security Policy: no inline scripts or
  `style` attributes.
- Docker labels (`vuldeploy.*`) are the source of truth for what is
  deployed. The SQLite database only adds metadata (owners, expiry,
  progress).
- New settings go in `internal/config` (key list, defaults, template and
  README table).
- Never commit `.env`, `data/` or a Vulhub checkout.
