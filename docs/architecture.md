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
| Sandbox lifecycle | `node-agent` calls `runsc` directly | One Kubernetes pod per sandbox is too slow to create and overloads etcd at 10k with churn. |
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
   node-agent ──▶ runsc ──▶ sandboxes (each: own cgroup, netns, overlay)
   local NVMe: unpacked images, template snapshots, hibernated sandboxes
```

Later, each cloud is a cell with this shape, and a global router maps each
sandbox to its cell. Snapshots stay in the cell that made them.

## The agent inside the sandbox

A sandbox receives exactly three values: `SESSION_TOKEN`, `GATEWAY_URL` and
`SESSION_ID`. The token only works from that sandbox's network and only for
that session.

Everything leaving the sandbox goes through the gateway:

| Traffic | What the gateway does |
|---|---|
| LLM calls | Sandbox sends only new messages. Gateway rebuilds the full history from its database, adds the real API key, enforces cost caps, records usage. |
| Git and GitHub | Injects a short-lived, single-repo token. Pushes only to `agent/*` branches. |
| Remote MCP servers | Injects the user's stored auth for that server. |
| Package registries and other hosts | Allow-list. Cloud metadata and private IP ranges are always blocked. |
| Workspace files | Hands out presigned object-storage URLs scoped to the session. |

Stdio MCP servers run inside the sandbox as child processes of the agent,
because they are untrusted code too.

The agent code talks to a small gateway interface (`invoke_llm`,
`persist_messages`). A direct implementation calls the LLM itself, for local
development and evals under the Docker backend.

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

## Security baseline (target, mostly not built yet)

- No network by default (built: `--network=none`). Later: all egress through
  a proxy with allow/deny lists and rate limits.
- Block `169.254.169.254` and private ranges from sandboxes.
- cgroup v2 limits on memory, CPU and pids per sandbox (written into the OCI
  config; enforcement not yet verified on a real node).
- Secrets are injected by the egress proxy and never enter the sandbox.
- The node-agent API requires a token when not on loopback (built).
