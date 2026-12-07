// Command mcpcall calls MCP tools of a GoPensieve instance like an agent
// would: it registers itself (Dynamic Client Registration), lets you
// authorize it in the browser (OAuth 2.1 with PKCE) and runs the calls of a
// JSON file. Useful to check an instance and for client compatibility tests.
//
//	go run ./tests/mcpcall -url http://localhost:8083/mcp -calls calls.json
//
// calls.json is a list of {"tool": "...", "arguments": {...}}. In a write
// call, "$HEAD" is replaced by the current head of the idea named by
// workspace_id and idea_id (read with idea_get right before the call).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"
)

type call struct {
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments"`
}

func main() {
	endpoint := flag.String("url", "http://localhost:8080/mcp", "MCP endpoint of the instance")
	file := flag.String("calls", "", "JSON file with the calls")
	port := flag.Int("port", 33418, "local port for the OAuth redirect")
	flag.Parse()
	if err := run(*endpoint, *file, *port); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(endpoint, file string, port int) error {
	var calls []call
	if file != "" {
		b, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, &calls); err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
	}
	redirect := fmt.Sprintf("http://127.0.0.1:%d/callback", port)
	codes := make(chan *auth.AuthorizationResult, 1)
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if e := q.Get("error"); e != "" {
			fmt.Fprintln(w, "Authorization failed:", e)
			codes <- nil
			return
		}
		fmt.Fprintln(w, "Authorized. You can close this tab.")
		codes <- &auth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}
	})}
	go srv.Serve(ln)
	defer srv.Close()

	h, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
			ClientName: "mcpcall", RedirectURIs: []string{redirect},
			GrantTypes: []string{"authorization_code", "refresh_token"}, TokenEndpointAuthMethod: "none",
		}},
		AuthorizationCodeFetcher: func(ctx context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			fmt.Println("AUTHORIZE:", args.URL)
			select {
			case res := <-codes:
				if res == nil {
					return nil, errors.New("authorization was denied")
				}
				return res, nil
			case <-time.After(10 * time.Minute):
				return nil, errors.New("no authorization within 10 minutes")
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	})
	if err != nil {
		return err
	}
	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "mcpcall", Version: "1"}, nil)
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, OAuthHandler: h, DisableStandaloneSSE: true}, nil)
	if err != nil {
		return err
	}
	defer cs.Close()
	for _, c := range calls {
		if err := resolveHead(ctx, cs, c.Arguments); err != nil {
			return err
		}
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: c.Tool, Arguments: c.Arguments})
		if err != nil {
			return fmt.Errorf("%s: %w", c.Tool, err)
		}
		b, _ := json.MarshalIndent(res.StructuredContent, "", "  ")
		fmt.Printf("== %s (error: %v)\n%s\n", c.Tool, res.IsError, b)
		if res.IsError {
			return fmt.Errorf("%s failed", c.Tool)
		}
	}
	return nil
}

// resolveHead replaces "$HEAD" in the arguments with the head of the idea.
func resolveHead(ctx context.Context, cs *mcp.ClientSession, args map[string]any) error {
	needs := false
	for _, v := range args {
		if s, ok := v.(string); ok && s == "$HEAD" {
			needs = true
		}
	}
	if !needs {
		return nil
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "idea_get", Arguments: map[string]any{
		"workspace_id": args["workspace_id"], "idea_id": args["idea_id"]}})
	if err != nil || res.IsError {
		return fmt.Errorf("idea_get for $HEAD: %v", err)
	}
	b, _ := json.Marshal(res.StructuredContent)
	var out struct {
		Head string `json:"head"`
	}
	_ = json.Unmarshal(b, &out)
	if out.Head == "" {
		return errors.New("idea_get returned no head")
	}
	for k, v := range args {
		if s, ok := v.(string); ok && strings.EqualFold(s, "$HEAD") {
			args[k] = out.Head
		}
	}
	return nil
}
