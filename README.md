# agentbox

A recipe, with proof, for running AI agent sandboxes at scale across cloud
providers: up to 10,000 concurrent sandboxes at peak, 100–200 off-peak, on
Hetzner, AWS and Azure, for as little money as possible.

The repo has two jobs:

1. **Recipe:** working code and setup steps you can copy.
2. **Proof of work:** measured numbers for every claim (start time, snapshot
   size, sandboxes per node, cost), committed under `spike/results/`.

## The design in one paragraph

Sandboxes are isolated with [gVisor](https://gvisor.dev) (`runsc`), because it
needs no KVM and so runs on any VM in any cloud. A daemon called `sandboxd` on each worker
creates sandboxes by calling `runsc` directly; sandboxes are not Kubernetes
pods. New sandboxes start by restoring a memory snapshot instead of booting,
and idle sandboxes are checkpointed to disk to free RAM. The whole agent
(loop, tools, the user's MCP servers) runs inside the sandbox with no secrets;
a gateway outside holds every credential and the conversation history.
Kubernetes (k3s) only runs the control plane. Details: [docs/architecture.md](docs/architecture.md).
Why not Firecracker, Lambda MicroVMs or Nitro Sandboxes:
[docs/landscape.md](docs/landscape.md).

## Names

| Name | What it is |
|---|---|
| Sandbox | One isolated gVisor environment, for one user session |
| Agent | The LLM-driven program (Hermes, pi, a coding agent) that runs inside a sandbox. Not part of this repo |
| `sandboxd` | Daemon on each worker VM that manages the sandboxes on that VM. It never talks to an LLM |
| `gateway` | Service outside the sandboxes that holds credentials and filters everything leaving them |
| Scheduler | Planned service that picks which worker gets a new sandbox |

## Status

| Step | What | State |
|---|---|---|
| 0 | Spike: measure cold start, checkpoint, restore, density | Run on AWS, results below |
| 1 | `sandboxd`: create, exec, checkpoint, restore, destroy | Verified on real gVisor: hibernate and resume keep memory and files, clones work, memory and process limits hold. State is in memory, so restarting sandboxd forgets its sandboxes |
| 2 | Gateway: LLM proxy, session log, git proxy, egress allow-list | Built and tested locally, including real `git push` through it. Sessions are in memory. Sandboxes cannot reach it yet (no sandbox networking) |
| 3 | Agent image: Pi Durable inside the sandbox, talking only to the gateway | Works under plain Docker with a mock model, including kill-and-resume (`make agent-e2e`). Not yet run under gVisor or against a real model |
| 4 | Control plane: API, scheduler, Postgres state | Not started |
| 5 | Template snapshots and warm pools | Not started |
| 6 | Hibernate idle sandboxes, resume on demand; workspace sync to object storage | Not started |
| 7 | Observability | Not started |
| 8 | SDK | Not started |
| 9 | Load test to 10k across clouds | Not started |

## Measured results

AWS m6a.2xlarge (8 vCPU AMD EPYC 7R13, 32 GB), Ubuntu 24.04, gVisor
release-20261123.1, 26 November 2026. Raw data: `spike/results/`.

| Workload memory | Cold start | Checkpoint | Restore | Snapshot size |
|---|---|---|---|---|
| 200 MB | ~400 ms (5 runs, 395–414) | ~70 ms | ~92 ms (one run 120) | 210 MB |
| 1 GB | 1,405 ms (1 run) | 325 ms | 168 ms | 1,010 MB |

| Sandboxes restored | Total time | Host RAM per sandbox |
|---|---|---|
| 50 | 3.3 s | 221 MB |
| 120 | 8.8 s | 221 MB |

How to read these:

- The workload is a Python process that holds memory and ticks a counter. It
  stands in for an initialised agent; it is not an agent with a browser.
- Cold start includes the workload allocating its memory, which is the kind of
  start-up work a restore skips. Restore time is until the sandbox answers
  again; gVisor keeps loading memory pages in the background after that.
- gVisor adds about 21 MB per sandbox on top of the workload's 200 MB.
- Restores ran one after another on local disk, on one machine.

Also checked on that machine: a sandbox has no network, writes never reach the
shared rootfs on the host, a sandbox that exceeds its memory or process limit
is killed without affecting the host, and the gateway's egress proxy refuses
the cloud metadata address and the VM's private IP even when allow-listed.

## Run the spike (step 0)

On a fresh Ubuntu VM, as root:

```bash
git clone https://github.com/iamanishx/agentbox && cd agentbox
./spike/00-install.sh            # gVisor, Docker, jq
./spike/01-snapshot-bench.sh     # cold start vs checkpoint vs restore
./spike/02-density.sh 50         # host memory per sandbox, restoring 50
```

Each run appends a JSON line to `spike/results/`. Commit those files: they are
the proof. `MEM_MB=500 ./spike/01-snapshot-bench.sh` changes how much memory
the test workload holds.

## Run sandboxd

```bash
make test
make run-fake                    # in-memory backend, works on a laptop

curl -XPOST localhost:7070/v1/sandboxes \
  -d '{"id":"demo","rootfs":"/var/lib/agentbox-spike/rootfs","args":["sleep","infinity"],"memory_mb":512}'
curl -XPOST localhost:7070/v1/sandboxes/demo/exec -d '{"args":["echo","hi"]}'
curl -XPOST localhost:7070/v1/sandboxes/demo/checkpoint            # hibernate, returns a snapshot id
curl -XPOST localhost:7070/v1/snapshots/<snapshot-id>/restore -d '{"new_id":"demo"}'
curl -XDELETE localhost:7070/v1/sandboxes/demo
```

With real gVisor (as root on a worker): `./bin/sandboxd --backend=runsc`.
The agent refuses to listen on a non-loopback address unless `AGENTBOX_TOKEN`
is set, because its API runs arbitrary commands.

## Run the gateway

```bash
GATEWAY_ADMIN_TOKEN=change-me \
LLM_UPSTREAM_URL=https://api.anthropic.com LLM_AUTH_HEADER=x-api-key LLM_AUTH_VALUE=$REAL_KEY \
./bin/gateway

# Control plane opens a session; the returned token is all a sandbox gets.
curl -XPOST localhost:8080/admin/sessions -H 'Authorization: Bearer change-me' \
  -d '{"id":"s1","git_repo":"acme/app","git_token":"<github token>","allowed_hosts":["pypi.org",".npmjs.org"]}'
```

Inside the sandbox, with `TOKEN` set to the session token:

| Need | How |
|---|---|
| LLM | Point the SDK's base URL at `http://gateway:8080/llm` and use `TOKEN` as the API key |
| Git | `git clone http://session:$TOKEN@gateway:8080/git/acme/app.git`; pushes work only to `agent/*` branches |
| Other hosts | `HTTPS_PROXY=http://session:$TOKEN@gateway:8081` |
| Save history | `POST /v1/events` with any JSON; `GET /v1/events` to read it back |

Any provider works: for an OpenAI-style API set `LLM_AUTH_HEADER=Authorization`
and `LLM_AUTH_VALUE="Bearer <key>"`.

## Layout

```
spike/              step 0 benchmarks and their results
cmd/sandboxd/       per-node daemon: starts, freezes, restores and destroys sandboxes
cmd/gateway/        credential-holding proxy: the only way out of a sandbox
agent/              the agent image that runs inside a sandbox (Pi Durable); see agent/README.md
internal/sandbox/   Backend interface, runsc backend, fake backend, OCI config
internal/sandboxd/  sandboxd's HTTP API
internal/gateway/   sessions, LLM proxy, git proxy, egress proxy
docs/               architecture, landscape research, Hetzner k3s setup
```
