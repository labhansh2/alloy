# Programs and agent execution

**Proposal.** The [node loader](../sdk-reference/node.md#portable-project-metadata) accepts a name and an optional command. The CLI can run that command in the foreground. A [harness profile](../sdk-reference/harness.md) resolves native settings. Everything below extends those boundaries and remains open.

## Proposed optional node declarations

A simple script or existing project should also be able to describe what it needs in optional YAML, without moving its implementation or lifecycle into that file. For example, **this richer schema is illustrative and not accepted today**:

```yaml
name: research-worker
run:
  command: [python, main.py]
needs:
  providers: [openai]
  mcp: [notes-work]
events:
  subscribe: [research.requested.v1]
  publish: [research.completed.v1]
```

Declarations describe requests; server policy grants access. YAML alone must not grant permissions, start the program, or retroactively queue events. Ordinary SDK programs remain free to omit it.

### Connection and identity questions

These remain open for the future declaration/SDK design, rather than extending today's CLI binding rules by assumption:

- Whether a server URL belongs in YAML, a separate local binding, environment/options, or another connection mechanism; precedence and portability need design.
- How a self-managed program selects and authenticates to a server, obtains its Alloy identity, and reconnects without depending on CLI-owned startup.
- How reusable node definitions relate to installations, running instances, and durable inbox ownership, especially when several instances share work.
- How YAML requirements and code configuration compose without duplicate or conflicting declarations. Secret values must remain outside portable YAML.

### Proposed YAML agent-call nodes

An additional future form is a standalone agent call using a harness profile, without handwritten launcher code:

```yaml
name: research
agent:
  profile: research-default
  prompt: Summarize the supplied research question.
```

Exact keys and input binding remain proposed. In this proposal an explicit model would override the profile's model default; omitting it would use that default. Behavior when neither supplies a model remains open. This form is not supported by today's loader/CLI, and resolving a profile does not launch a harness.

Use progressive disclosure: start with a profile and task, then expose model overrides, skills, sessions, and native harness options as needed. Local or remote execution needs explicit placement; a profile reference does not relocate work or make the caller's files available remotely. See [callable agents](#callable-agent-execution).

## Callable agent execution

**Future direction, not implemented by profile resolution.** A callable agent is an execution capability with a selected host, runtime identity, dependency/workspace access, and a run/session lifecycle. It should expose progress/streaming, results, cancellation, and coherent disconnection/recovery to both connected local interfaces and headless nodes. The UX goal is remote execution that feels local, not just generated launch configuration.

Adapt a harness's native server/client boundary where available, including OpenCode's. For harnesses without one, use a supported SDK/process interface behind a suitable runtime/session adapter. Test native-client compatibility per adapter/version rather than promise that arbitrary clients attach unchanged. The existing local relay examples are not a general remote-agent service.

Run/session identity and ownership, persistence, idempotency, time/resource limits, cancellation, reconnection, and result retention remain to be designed; no transparent migration or exactly-once execution is implied. Host-local endpoints and workspace paths refer to the execution host, not the caller's machine. A disconnected host is unavailable, not permission to silently relocate or replay work. Credentials stay where consumed unless explicitly delivered. Pairing/placement remain [architectural questions](distribution.md#pairing-direction), and invocation/dependency permissions remain [separate boundaries](distribution.md#proposed-service-authentication-and-remote-provisioning).

## Host capabilities

Nodes should eventually be able to request explicitly approved shell access on a selected server or node machine. That is separate from an ordinary program's direct OS access and is not granted by pairing or an agent profile. The execution/approval/isolation mechanism remains open.

Service-specific CLI operations are also deferred. Shared account setup does not make HTTP, MCP, and CLI tokens interchangeable. Any implementation must identify the execution host and credential ownership, preserve the user's existing configuration, and distinguish narrow supported operations from general shell authority. No CLI adapter catalog or execution protocol is selected.

## SDK ergonomics still to refine

The implemented API is a working foundation, not a finished authoring experience. Refine connection setup, identity/binding, cancellation, subscription ownership, and optional function wrappers against both small scripts and existing applications. Preserve native resource clients and shared event semantics while keeping each language idiomatic.

### Proposed `Send` and `OnReceive`

These are possible convenience names, not a decided rename: `Send` could publish to a subject, and `OnReceive` could open a durable inbox and run a handler. Keep separate subscription creation available so durable receipt can be established before a consumer runs. Current Go APIs remain `Publish`, `Subscribe`, and `Subscription.Run`; Python/wrapper sketches are not commitments to matching signatures.

### Proposed agent-invoked event tools

Today application code subscribes, invokes handlers, and publishes results. A future harness integration could let an agent publish/receive authorized events as tools. Tool shape, durable inbox ownership, acknowledgments, and agent policy still need design; exposing a tool must not silently change delivery semantics. Payload discovery and schema support remain [future messaging work](distribution.md#proposed-event-schemas-and-streams).

### Future Python sketch

**Illustrative only: there is no Python SDK today, and these names/signatures are not a settled API.** A small async client should fit into an existing application's lifecycle rather than require a new application framework:

```python
# Proposed API, not runnable with the current repository.
async def receive_work(alloy_node):
    inbox = await alloy_node.subscribe("research", "research.requested.v1")

    async def handle(event, context):
        # Validate the payload and perform ordinary Python work.
        await context.publish("research.completed.v1", {"request": event.id})

    await inbox.run(handle)
```

Optional wrappers/decorators could simplify registration later. Go, TypeScript, Python, and other clients should share delivery semantics without forcing identical language APIs or classes.
