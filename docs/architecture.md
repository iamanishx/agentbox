# Architecture

## Goals

- 10,000 concurrent sandboxes at peak, 100–200 off-peak.
- Untrusted, LLM-written code must not escape or reach other tenants.
- Lowest cost: cheap base capacity, burst capacity only while needed.
- Works on Hetzner, AWS and Azure.

## Decisions

| Decision | Choice | Why |
|---|---|---|
| Isolation | gVisor (`runsc`, systrap platform) | No KVM needed, so it runs on any cloud VM. Has built-in checkpoint/restore. Plain containers share the host kernel and are not safe for untrusted code. |
| Sandbox lifecycle | `sandboxd` calls `runsc` directly | One Kubernetes pod per sandbox is too slow to create and overloads etcd at 10k with churn. |
| Kubernetes | k3s, control plane services only | Good at running the API, scheduler, Postgres and monitoring. |
| Start-up | Restore from a template snapshot, plus warm pools | Skips boot and agent initialisation. |
| Idle sandboxes | Checkpoint to disk, restore on next request | Agents mostly wait. RAM is the main cost. |
| Multi-cloud | One independent cell per cloud, thin global router | A single Kubernetes cluster stretched across clouds is fragile (etcd latency, partitions, egress fees). |
| Agent loop | Inside the sandbox, with zero secrets | Users bring stdio MCP servers and repos, which need the loop next to them. Off-the-shelf agent harnesses run unchanged. Browser Use runs millions of agents this way. |
| Secrets and history | Held by a gateway outside the sandbox | Code in the sandbox can read anything the agent holds, so the agent must hold nothing worth stealing. History outside means a dead sandbox does not lose the session. |
| Backend | `sandbox.Backend` interface | Lets a node use Firecracker or a managed service later without changing the control plane. |

## Shape

```
              Control plane (k3s): API · scheduler · Postgres · monitoring
                                   │
        ┌──────────────────────────┼──────────────────────────┐
   worker node                worker node                worker node
   sandboxd ──▶ runsc ──▶ sandboxes (each: own cgroup, netns, overlay)
   local NVMe: unpacked images, template snapshots, hibernated sandboxes
```

Later, each cloud is a cell with this shape, and a global router maps each
sandbox to its cell. Snapshots stay in the cell that made them.

## The agent inside the sandbox

A sandbox receives exactly three values: `SESSION_TOKEN`, `GATEWAY_URL` and
`SESSION_ID`. The token only works from that sandbox's network and only for
that session.

Everything leaving the sandbox goes through the gateway:

| Traffic | What the gateway does | State |
|---|---|---|
| LLM calls (`/llm/...`) | Forwards to the provider unchanged, replacing the session token with the real API key. Works with any SDK by pointing its base URL at the gateway. Counts requests per session and enforces a cap. | Built |
| Session log (`/v1/events`) | Append-only log of whatever the agent posts (messages, tool calls). A replacement sandbox reads it back to continue. | Built, in memory |
| Git (`/git/<owner>/<repo>.git`) | Only the session's one repo. Adds the real token. Refuses any push that touches a ref outside `refs/heads/agent/`. | Built |
| Other egress (forward proxy) | Per-session host allow-list. Refuses loopback, private, link-local (cloud metadata) and CGNAT addresses after DNS resolution. Ports 80 and 443 only. | Built |
| Remote MCP servers | Inject the user's stored auth for that server. | Planned; today they can only be allow-listed |
| Workspace files | Presigned object-storage URLs scoped to the session. | Planned |
| Token-based cost caps | Read usage from provider responses. | Planned; today the cap is a request count |

Stdio MCP servers run inside the sandbox as child processes of the agent,
because they are untrusted code too.

The gateway does not rebuild conversation history for the agent. Agent
harnesses already send the full history on each LLM call; the session log is
what makes the sandbox replaceable.

The agent is Pi Durable (see `agent/`). It commits each model turn and each
tool call's intent to a SQLite file before acting, so two things protect a
session: a gVisor snapshot restores it quickly on the same node, and the
durable log lets a brand-new sandbox continue it if the snapshot is gone. An
interrupted command is not re-run; the model is told and decides. So far the
image has only run under plain Docker.

Not built yet: the network path from a gVisor sandbox to the gateway. Sandboxes
still start with `--network=none`. That needs a per-sandbox network namespace
whose only route is to the gateway, and has to be built and tested on a real
node.

Consequences:

- A sandbox is hibernated between turns, not during one.
- Hiding a token does not remove the capability: an injected agent can still
  push to the allowed repo through the gateway. Scope tokens tightly and log
  every proxied request.
- After a restore, open connections are gone; the agent retries its call.

## Two kinds of snapshot

| | Template | Session |
|---|---|---|
| Taken | Once per image, after the agent runtime has initialised | When a sandbox has been idle |
| Restored | Many times, as new sandboxes | Once, as the same sandbox |
| Saves | Start-up time | RAM |

## Known constraints of gVisor checkpoint/restore

- Restore needs the same `runsc` version and compatible CPU features, so
  snapshots are tied to a node class.
- Every copy of a template starts with identical in-memory state. Random
  seeds, IDs and tokens must be regenerated after restore, and templates must
  not contain secrets.
- Network connections do not survive. The agent runtime must reconnect.
- A terminal cannot be checkpointed, so sandboxes run without one.

## Found while testing on real gVisor

- `runsc` resolves container IDs by prefix. Two sandboxes where one ID is a
  prefix of the other ("sbx-1", "sbx-10") become ambiguous, so sandboxd
  refuses such pairs. The control plane should issue fixed-length IDs.
- The memory and process limits apply to the whole sandbox. Going over either
  kills the sandbox, not only the offending process.
- A detached sandbox inherits the file descriptors of the command that started
  it. Starting one with a pipe attached blocks the caller until the sandbox
  exits, so sandboxd gives it a log file instead.
- gVisor releases are now an archive of `runsc` plus helper binaries in
  `gvisor-bin/`, which must be installed together.

## Security baseline (target, mostly not built yet)

- No network by default (built: `--network=none`). Later: all egress through
  a proxy with allow/deny lists and rate limits.
- Block `169.254.169.254` and private ranges from sandboxes.
- cgroup v2 limits on memory, CPU and pids per sandbox (built and verified).
- Secrets are injected by the egress proxy and never enter the sandbox.
- The `sandboxd` API requires a token when not on loopback (built).
