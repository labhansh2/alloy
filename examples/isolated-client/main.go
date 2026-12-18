package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"alloy/internal/wire"
	"alloy/node"
)

const secretPath = "/run/secrets/client"
const label = "owner"

// Direct denial probes must never send the bearer token through a proxy or redirect.
var direct = &http.Client{
	Transport:     &http.Transport{},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func main() {
	if len(os.Args) != 2 {
		fail("expected server URL")
	}

	endpoint := os.Args[1]

	data, err := os.ReadFile(secretPath)
	if err != nil || len(data) < 32 {
		fail("read scoped token")
	}

	token := string(data)

	if _, err := node.New(node.Config{Name: label, ServerName: "isolated"}); !errors.Is(err, os.ErrNotExist) {
		fail("expected missing local binding")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	n, err := node.New(node.Config{Name: label, ServerURL: endpoint, ClientToken: token})
	if err != nil {
		fail("configure node")
	}

	// Probe the gateway directly too: SDK resolution alone cannot prove that
	// bypassing it is denied, or distinguish rejection from network failure.
	allowed := wire.HTTPGatewayPath("reports") + "/daily"

	status := probe(ctx, endpoint+wire.HTTPAccessPath("reports"), token, "")
	if status == 401 {
		expect("inactive gateway", probe(ctx, endpoint+allowed, token, ""), 401)
		fmt.Println("inactive")

		return
	}

	expect("resolve reports", status, 204)

	conn, err := n.HTTP(ctx, "reports")
	if err != nil {
		fail("resolve reports")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, conn.BaseURL()+"daily", nil)
	if err != nil {
		fail("create report request")
	}

	resp, err := conn.HTTPClient().Do(req)
	if err != nil {
		fail("fetch report")
	}

	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()

	if err != nil || resp.StatusCode != 200 || string(body) != "daily report" {
		fail("unexpected report")
	}

	if _, err := n.Publish(ctx, "reports.read", true); err != nil {
		fail("publish receipt")
	}

	expect("private subject", probe(ctx, endpoint+wire.PublishPath, token, `{"subject":"private.read","payload":true}`), 403)
	expect("private resource", probe(ctx, endpoint+wire.HTTPGatewayPath("private")+"/daily", token, ""), 403)
	expect("bad token", probe(ctx, endpoint+allowed, token+"x", ""), 401)
	expect("missing token", probe(ctx, endpoint+allowed, "", ""), 401)
	fmt.Println("scoped")
}

func probe(ctx context.Context, url, token, body string) int {
	method := http.MethodGet
	if body != "" {
		method = http.MethodPost
	}

	req, err := http.NewRequestWithContext(ctx, method, url, strings.NewReader(body))
	if err != nil {
		fail("create probe")
	}

	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	req.Header.Set("X-Alloy-Node", label)

	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := direct.Do(req)
	if err != nil {
		fail("reach host.docker.internal")
	}

	resp.Body.Close()

	return resp.StatusCode
}

func expect(operation string, got, want int) {
	if got != want {
		fail(fmt.Sprintf("%s: got %d, want %d", operation, got, want))
	}
}

func fail(message string) {
	fmt.Fprintln(os.Stderr, message)
	os.Exit(1)
}
