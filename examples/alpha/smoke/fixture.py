"""Deterministic Responses upstream and assertions for the container smoke run."""

import http.server
import json
import os
import re
import signal
import sqlite3
import subprocess
import sys
import threading
from pathlib import Path


class Responses(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(b'{"data":[],"models":[]}')

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        if (
            self.path.split("?")[0] != "/v1/responses"
            or self.headers.get("Authorization") != "Bearer smoke-upstream"
            or body["model"] != "gpt-6-luna"
        ):
            self.send_error(400, "unexpected fixture request")
            return

        prompt = json.dumps(body)
        previous = re.search(r"General Notes discussion point (\d+)", prompt)
        if "Start the conversation: find General Notes" in prompt:
            turn = 1
        elif "Reply to this message from the other participant" in prompt and previous:
            turn = int(previous[1]) + 1
        else:
            self.send_error(400, "unexpected fixture prompt")
            return

        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        text = f"General Notes discussion point {turn} connects to the study journal."
        for index, (kind, data) in enumerate(response_events(str(turn), text, body["model"])):
            event = json.dumps(dict(data, type=kind, sequence_number=index))
            self.wfile.write(f"event: {kind}\ndata: {event}\n\n".encode())
            self.wfile.flush()


def response_events(turn, text, model):
    item_id = "msg_" + turn
    part = dict(type="output_text", text=text, annotations=[], logprobs=[])
    item = dict(id=item_id, type="message", status="completed", role="assistant", content=[part])
    usage = dict(
        input_tokens=10, output_tokens=10, total_tokens=20,
        input_tokens_details=dict(cached_tokens=0), output_tokens_details=dict(reasoning_tokens=0),
    )
    response = dict(
        id="resp_" + turn, object="response", created_at=1796112000,
        status="completed", model=model, output=[item], usage=usage,
    )
    position = dict(output_index=0, content_index=0, item_id=item_id)
    return [
        ("response.created", dict(response=dict(response, status="in_progress", output=[], usage=None))),
        ("response.output_item.added", dict(output_index=0, item=dict(item, status="in_progress", content=[]))),
        ("response.content_part.added", dict(position, part=dict(part, text=""))),
        ("response.output_text.delta", dict(position, delta=text, logprobs=[])),
        ("response.output_text.done", dict(position, text=text, logprobs=[])),
        ("response.content_part.done", dict(position, part=part)),
        ("response.output_item.done", dict(output_index=0, item=item)),
        ("response.completed", dict(response=response)),
    ]


def serve():
    with http.server.ThreadingHTTPServer(("127.0.0.1", 0), Responses) as upstream:
        threading.Thread(target=upstream.serve_forever, daemon=True).start()
        server = subprocess.Popen(
            ["/bin/alpha-smoke"],
            env=dict(os.environ, SMOKE_UPSTREAM=f"http://127.0.0.1:{upstream.server_port}"),
        )
        signal.signal(signal.SIGTERM, lambda *_: server.terminate())
        try:
            return server.wait()
        finally:
            upstream.shutdown()


def verify(message_id):
    clients = {name.lower() for name in Path("/tmp/notion-tool-clients.txt").read_text().splitlines()}
    assert any("codex" in name for name in clients), clients
    assert any("opencode" in name for name in clients), clients

    with sqlite3.connect("file:/tmp/events.sqlite?mode=ro", uri=True) as db:
        deliveries = db.execute(
            "SELECT owner_key, state, attempts, events.id FROM deliveries "
            "JOIN events ON events.sequence = deliveries.event_sequence "
            "ORDER BY event_sequence"
        ).fetchall()
        db.row_factory = sqlite3.Row
        events = db.execute(
            "SELECT id AS event_id, subject, producer, correlation_id, causation_id, payload "
            "FROM events WHERE subject IN (?, ?) ORDER BY sequence",
            ("alpha.harness.codex.message.v1", "alpha.harness.opencode.message.v1"),
        ).fetchall()

    # Production route logs intentionally omit payloads, identities and lineage.
    # Inspect only this disposable fixture's DB; do not expand production logging.
    logged = [json.loads(line) for line in Path("/tmp/relay.jsonl").read_text().splitlines()]
    rows = {row["event_id"]: row for row in logged}
    assert len(events) >= 6, len(events)
    assert deliveries[0] == ("scoped:event-subscriber-node", "acknowledged", 1, message_id), deliveries
    for index, row in enumerate(events[:6]):
        producer = "opencode" if index % 2 else "codex"
        receiver = "codex" if index % 2 else "opencode"
        assert row["subject"] == f"alpha.harness.{producer}.message.v1", row
        assert row["producer"] == producer + "-relay-node", row
        assert row["correlation_id"] == events[0]["event_id"], dict(row)
        assert rows[row["event_id"]]["route"] == "/v1/events", rows
        assert rows[row["event_id"]]["subject"] == row["subject"], rows
        assert not {"payload", "producer", "correlation_id", "causation_id"}.intersection(rows[row["event_id"]]), rows
        assert row["causation_id"] == (events[index - 1]["event_id"] if index else ""), dict(row)
        assert json.loads(row["payload"]) == f"General Notes discussion point {index + 1} connects to the study journal.", dict(row)
        if index < 5:
            assert deliveries[index + 1] == ("scoped:" + receiver + "-relay-node", "acknowledged", 1, row["event_id"]), deliveries

    print(f"Offline event {message_id} delivered after subscriber restart.")
    print("Relay: six alternating Notion-enabled messages, five acknowledged replies, one conversation.")


if __name__ == "__main__":
    if len(sys.argv) == 2:
        verify(sys.argv[1])
    else:
        sys.exit(serve())
