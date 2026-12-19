package auth

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
)

const initializeResult = `{"jsonrpc":"2.0","id":"a","result":{"protocolVersion":"2025-11-25","capabilities":{},"serverInfo":{"name":"public","version":"1"}}}`

func TestPublicInitializationReplaysSSE(t *testing.T) {
	const (
		notification = `{"jsonrpc":"2.0","method":"notifications/message","params":{}}`
		proof        = "data: " + initializeResult + "\n\n"
	)

	// The long name spans the reader buffer. The event uses two data lines,
	// different wire escapes for the same ID, and CRLF framing.
	multiline := "data: {\"jsonrpc\":\"2.0\",\"id\":\"\\u0061\",\r\n" +
		"data: \"result\":{\"protocolVersion\":\"2025-11-25\",\"capabilities\":{}," +
		"\"serverInfo\":{\"name\":\"" + strings.Repeat("x", 6000) + "\",\"version\":\"1\"}}}\r\n\r\n"
	primed := ": hello\r\n\r\nid: first\r\ndata:\r\n\r\n" +
		"event: message\n" + "data: " + notification + "\n\n"

	const tail = ": after proof\r\n\r\n"

	for _, tc := range []struct {
		name    string
		wire    string
		proves  bool
		oneByte bool
	}{
		{name: "split multiline after priming", wire: primed + multiline + tail, proves: true, oneByte: true},
		{name: "read ahead after proof", wire: proof + tail, proves: true},
		{name: "custom event is not a message", wire: "event: other\n" + proof},
		{name: "id mismatch is terminal", wire: strings.Replace(proof, `"a"`, `"b"`, 1) + proof},
		{name: "rpc error is terminal", wire: "data: {\"jsonrpc\":\"2.0\",\"id\":\"a\",\"error\":{\"code\":-1,\"message\":\"failure\"}}\n\n" + proof},
		{name: "malformed message is terminal", wire: "data: {not json}\n\n" + proof},
		{name: "call is not a notification", wire: "data: {\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"ping\"}\n\n" + proof},
		{name: "priming then eof", wire: primed},
		{name: "unterminated result", wire: strings.TrimSuffix(proof, "\n")},
		{name: "proof ends at the limit", wire: ":" + strings.Repeat("x", initializePrefixLimit-len(proof)-3) + "\n\n" + proof + tail, proves: true},
		{name: "proof exceeds the limit", wire: ":" + strings.Repeat("x", initializePrefixLimit-len(proof)-2) + "\n\n" + proof + tail},
		{name: "bound counts preceding frames", wire: strings.Repeat(":x\n\n", initializePrefixLimit/4) + proof},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reader io.Reader = strings.NewReader(tc.wire)
			if tc.oneByte {
				reader = iotest.OneByteReader(reader)
			}

			checkInitialization(t, "text/event-stream; charset=utf-8", tc.wire, reader, tc.proves)
		})
	}
}

func TestPublicInitializationRequiresValidJSONResult(t *testing.T) {
	for _, tc := range []struct {
		name   string
		wire   string
		proves bool
	}{
		{name: "matching result", wire: initializeResult, proves: true},
		{name: "mismatched result", wire: strings.Replace(initializeResult, `"a"`, `"other"`, 1)},
		{name: "duplicate id", wire: strings.Replace(initializeResult, `"id"`, `"id":"other","id"`, 1)},
		{name: "error result", wire: `{"jsonrpc":"2.0","id":"a","error":{"code":-1,"message":"failure"}}`},
		{name: "result and error", wire: strings.Replace(initializeResult, `"result"`, `"error":null,"result"`, 1)},
		{name: "wrong field case", wire: strings.Replace(initializeResult, `"protocolVersion"`, `"ProtocolVersion"`, 1)},
		{name: "duplicate result field", wire: strings.Replace(initializeResult, `"capabilities"`, `"capabilities":null,"capabilities"`, 1)},
		{name: "missing version", wire: strings.Replace(initializeResult, `,"version":"1"`, "", 1)},
		{name: "not rpc", wire: `{"message":"HTTP 200 is not enough"}`},
		{name: "trailing document", wire: initializeResult + "{}"},
		{name: "oversized", wire: initializeResult + strings.Repeat(" ", initializePrefixLimit)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkInitialization(t, "application/json", tc.wire, strings.NewReader(tc.wire), tc.proves)
		})
	}
}

func checkInitialization(t *testing.T, mediaType, wire string, reader io.Reader, proves bool) {
	t.Helper()

	body := &trackedBody{Reader: reader}
	response := &http.Response{Header: http.Header{"Content-Type": {mediaType}}, Body: body}

	if got := publicInitialization(response, "a"); got != proves {
		t.Errorf("public initialization proof = %t, want %t", got, proves)
	}

	replayed, err := io.ReadAll(response.Body)
	if err != nil || string(replayed) != wire {
		t.Fatalf("response bytes changed: got %d, want %d, read error: %v", len(replayed), len(wire), err)
	}

	if err := response.Body.Close(); err != nil || !body.closed {
		t.Fatalf("original response body not closed: %v", err)
	}
}

type trackedBody struct {
	io.Reader
	closed bool
}

func (b *trackedBody) Close() error {
	b.closed = true

	return nil
}
