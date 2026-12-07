package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/pflag"
)

type echoIn struct {
	Text string `json:"text"`
}

func testDoor(t *testing.T) string {
	srv := mcp.NewServer(&mcp.Implementation{Name: "door", Version: "1"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "echo", Description: "echo"}, func(_ context.Context, _ *mcp.CallToolRequest, in echoIn) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "echo:" + in.Text}}}, nil, nil
	})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Stateless: true})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer t0k" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts.URL + "/mcp"
}

func TestDoorRelayForwardsTools(t *testing.T) {
	url := testDoor(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	relayT, clientT := mcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- runDoorRelay(ctx, url, "t0k", relayT) }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "1"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for tool, err := range cs.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, tool.Name)
	}
	if len(names) != 1 || names[0] != "echo" {
		t.Fatalf("tools = %v", names)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "hi"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Content[0].(*mcp.TextContent).Text; got != "echo:hi" {
		t.Fatalf("got %q", got)
	}
	cs.Close()
	<-done
}

func TestDoorRelayWrongTokenFails(t *testing.T) {
	url := testDoor(t)
	relayT, _ := mcp.NewInMemoryTransports()
	if err := runDoorRelay(context.Background(), url, "bad", relayT); err == nil {
		t.Fatal("expected error")
	}
}

func TestDoorRelayRejectsMissingEnv(t *testing.T) {
	t.Setenv("LYK_DOOR_URL", "")
	t.Setenv("LYK_DOOR_TOKEN", "")
	root := Root(strings.NewReader(""), &bytes.Buffer{})
	root.SetArgs([]string{"door-relay"})
	err := root.Execute()
	if err == nil || err.Error() != "door relay: LYK_DOOR_URL and LYK_DOOR_TOKEN required" {
		t.Fatalf("err = %v", err)
	}
}

func TestDoorRelayTokenNotInArgs(t *testing.T) {
	cmd := doorRelayCmd(&env{})
	cmd.Flags().VisitAll(func(f *pflag.Flag) { t.Errorf("unexpected flag %s", f.Name) })
	if !cmd.Hidden {
		t.Error("must be hidden")
	}
}
