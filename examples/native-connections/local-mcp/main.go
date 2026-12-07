// Optional real local MCP server: lists the files in its working directory.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	port := flag.Int("port", 3001, "loopback port; 0 chooses an available port")

	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := mcp.NewServer(&mcp.Implementation{Name: "workspace", Version: "1"}, nil)
	mcp.AddTool(srv, &mcp.Tool{Name: "workspace_files", Description: "List files in this server's working directory"},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			entries, err := os.ReadDir(".")
			if err != nil {
				return nil, nil, err
			}

			var names []string
			for _, entry := range entries {
				names = append(names, entry.Name())
			}

			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.Join(names, "\n")}}}, nil, nil
		})

	mux := http.NewServeMux()
	mux.Handle("/mcp", mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil))

	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		log.Fatal(err)
	}

	web := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	done := make(chan struct{})

	go func() {
		defer close(done)

		<-ctx.Done()

		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		_ = web.Shutdown(shutdown)
		_ = web.Close()
	}()

	log.Printf("Local MCP: http://%s/mcp", listener.Addr())
	err = web.Serve(listener)

	stop()
	<-done

	if err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
