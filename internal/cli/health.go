package cli

import (
	"context"
	"net"
	"net/http"
	"time"

	"github.com/spf13/cobra"

	"github.com/dover247/vuldeploy/internal/lab"
)

// healthURL is the /healthz address of a server listening on listen: a
// wildcard host ("", 0.0.0.0, ::) is reached on the loopback address.
func healthURL(listen string) (string, error) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", lab.Errorf("invalid listen address %q: %v", listen, err)
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::", "[::]":
		host = "::1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/healthz", nil
}

func (a *app) cmdHealthcheck() *cobra.Command {
	return &cobra.Command{
		Use: "healthcheck", Short: "Check that the web platform answers (for container health checks)", Args: cobra.NoArgs,
		Long: `Call /healthz on the address the web platform listens on, as set by
'listen' in the config file or VULDEPLOY_LISTEN. Exits 0 when it answers.
The container image uses it as its health check.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			url, err := healthURL(a.s.Listen)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 4*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				return err
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				return lab.Errorf("%s: %v", url, err)
			}
			res.Body.Close()
			if res.StatusCode != http.StatusOK {
				return lab.Errorf("%s answered %s", url, res.Status)
			}
			a.info("ok: %s", url)
			return nil
		},
	}
}
