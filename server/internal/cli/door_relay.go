package cli

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

// doorRelayCmd lets stdio-only ACP CLIs reach the daemon's HTTP door. It takes
// no flags: the token must come from the environment, never argv.
func doorRelayCmd(e *env) *cobra.Command {
	return &cobra.Command{
		Use:    "door-relay",
		Hidden: true,
		Args:   cobra.NoArgs,
		// No config or sign-in: the relay runs inside a run's sandbox.
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
		RunE: func(cmd *cobra.Command, _ []string) error {
			url, token := os.Getenv("LYK_DOOR_URL"), os.Getenv("LYK_DOOR_TOKEN")
			if url == "" || token == "" {
				return errors.New("door relay: LYK_DOOR_URL and LYK_DOOR_TOKEN required")
			}
			return runDoorRelay(cmd.Context(), url, token, &mcp.IOTransport{Reader: io.NopCloser(e.in), Writer: nopWriteCloser{e.out}})
		},
	}
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

// runDoorRelay mirrors the door's tools onto t and forwards each call.
func runDoorRelay(ctx context.Context, url, token string, t mcp.Transport) error {
	client := mcp.NewClient(&mcp.Implementation{Name: "lyk-door-relay", Version: "1"}, nil)
	door, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             url,
		HTTPClient:           &http.Client{Transport: bearerTransport{token}},
		DisableStandaloneSSE: true, // the door is stateless
	}, nil)
	if err != nil {
		return err
	}
	defer door.Close()

	srv := mcp.NewServer(&mcp.Implementation{Name: "lyk_door", Version: "1"}, nil)
	for tool, err := range door.Tools(ctx, nil) {
		if err != nil {
			return err
		}
		srv.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return door.CallTool(ctx, &mcp.CallToolParams{Name: req.Params.Name, Arguments: req.Params.Arguments})
		})
	}
	return srv.Run(ctx, t)
}
