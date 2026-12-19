package auth

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"

	native "github.com/modelcontextprotocol/go-sdk/mcp"
)

const initializePrefixLimit = 1 << 20

// initialization recognizes one unambiguous initialization object, not a batch
// or an application/tool operation. The gateway supplies a private reader.
func initialization(r *http.Request) any {
	if r.Method != http.MethodPost || r.Header.Get("Mcp-Session-Id") != "" || r.Body == nil {
		return nil
	}

	methods := r.Header.Values("Mcp-Method")
	if len(methods) > 1 || len(methods) == 1 && methods[0] != "initialize" || len(r.Header.Values("Mcp-Name")) != 0 {
		return nil
	}

	for name := range r.Header {
		if strings.HasPrefix(http.CanonicalHeaderKey(name), "Mcp-Param-") {
			return nil
		}
	}

	data, err := io.ReadAll(io.LimitReader(r.Body, initializePrefixLimit+1))
	if err != nil || len(data) > initializePrefixLimit {
		return nil
	}

	fields := uniqueObject(data)

	var method string
	if !rpcEnvelope(fields) || json.Unmarshal(fields["method"], &method) != nil || method != "initialize" || fields["result"] != nil || fields["error"] != nil {
		return nil
	}

	return rpcID(fields["id"])
}

// Unique envelope keys prevent ambiguous method, ID, and result fields.
func uniqueObject(data []byte) map[string]json.RawMessage {
	d := json.NewDecoder(bytes.NewReader(data))

	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return nil
	}

	fields := make(map[string]json.RawMessage)

	for d.More() {
		key, err := d.Token()

		name, ok := key.(string)
		if err != nil || !ok || fields[name] != nil {
			return nil
		}

		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil
		}

		fields[name] = value
	}

	if end, err := d.Token(); err != nil || end != json.Delim('}') {
		return nil
	}

	if _, err := d.Token(); err != io.EOF {
		return nil
	}

	return fields
}

func rpcEnvelope(fields map[string]json.RawMessage) bool {
	var version string

	return json.Unmarshal(fields["jsonrpc"], &version) == nil && version == "2.0"
}

// MCP IDs are strings or integers. Compare values, including escaped strings.
func rpcID(data json.RawMessage) any {
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		return nil
	}

	var number int64
	if json.Unmarshal(data, &number) == nil {
		return number
	}

	var text string
	if json.Unmarshal(data, &text) == nil {
		return text
	}

	return nil
}

type replayBody struct {
	io.Reader
	io.Closer
}

// Inspect the prefix within the gateway exchange context, without altering the
// downstream stream. The tee captures even bytes buffered beyond the proof.
func publicInitialization(response *http.Response, id any) bool {
	if response.Body == nil {
		return false
	}

	body := response.Body

	var prefix bytes.Buffer

	defer func() {
		response.Body = replayBody{Reader: io.MultiReader(bytes.NewReader(prefix.Bytes()), body), Closer: body}
	}()

	contentType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	switch contentType {
	case "application/json":
		_, err := io.Copy(&prefix, io.LimitReader(body, initializePrefixLimit+1))

		return err == nil && prefix.Len() <= initializePrefixLimit && inspectInitialization(prefix.Bytes(), id) == initializeConfirmed
	case "text/event-stream":
		bounded := io.LimitReader(body, initializePrefixLimit)

		return streamInitialization(bufio.NewReader(io.TeeReader(bounded, &prefix)), id)
	default:
		return false
	}
}

func streamInitialization(reader *bufio.Reader, id any) bool {
	var (
		event string
		data  bytes.Buffer
	)

	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			// The proof must be a complete event, even at EOF or the byte limit.
			return false
		}

		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if line == "" {
			if (event == "" || event == "message") && len(bytes.TrimSpace(data.Bytes())) != 0 {
				switch inspectInitialization(data.Bytes(), id) {
				case initializeConfirmed:
					return true
				case initializeUnproven:
					return false
				}
			}

			event = ""

			data.Reset()

			continue
		}

		field, value, ok := strings.Cut(line, ":")
		if !ok {
			return false // The native client rejects malformed event lines.
		}

		switch field {
		case "event":
			event = strings.TrimSpace(value)
		case "data":
			data.WriteString(strings.TrimPrefix(value, " "))
			data.WriteByte('\n')
		}
	}
}

type initializeEvidence int

const (
	initializeUnproven initializeEvidence = iota
	initializeNotification
	initializeConfirmed
)

func inspectInitialization(data []byte, id any) initializeEvidence {
	fields := uniqueObject(data)
	if !rpcEnvelope(fields) || fields["error"] != nil {
		return initializeUnproven
	}

	if fields["method"] != nil {
		var method string
		if fields["id"] == nil && fields["result"] == nil && json.Unmarshal(fields["method"], &method) == nil && method != "" {
			return initializeNotification
		}

		return initializeUnproven
	}

	if id == nil || rpcID(fields["id"]) != id || !validInitializeResult(fields["result"]) {
		return initializeUnproven
	}

	return initializeConfirmed
}

func validInitializeResult(data json.RawMessage) bool {
	result := uniqueObject(data)
	info := uniqueObject(result["serverInfo"])

	for _, field := range []json.RawMessage{result["protocolVersion"], info["name"], info["version"]} {
		var text string
		if json.Unmarshal(field, &text) != nil || text == "" {
			return false
		}
	}

	var capabilities *native.ServerCapabilities

	return json.Unmarshal(result["capabilities"], &capabilities) == nil && capabilities != nil
}
