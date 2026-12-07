# agent

The program that runs inside an agentbox sandbox. It is
[Pi Durable](https://github.com/earendil-works/pi/tree/main/packages/durable)
with its coding tools (`read`, `write`, `edit`, `bash`) and a small runner that
wires it to the gateway.

## Contract

The container receives three values and nothing else:

| Variable | Use |
|---|---|
| `SESSION_TOKEN` | Sent to the gateway as the API key. The gateway swaps it for the real key |
| `GATEWAY_URL` | Where the gateway is. Model calls go to `$GATEWAY_URL/llm/v1` |
| `SESSION_ID` | Names the session |

The runner removes all three from its environment before any tool runs, so a
command the model executes cannot read them from `env`.

Optional: `MODEL_ID` (default `default`), `REQUEST_ID` (default
`<SESSION_ID>-1`), `AGENT_INSTRUCTIONS`, `STATE_DIR` (default `/state`),
`WORK_DIR` (default `/workspace`).

The gateway must front an OpenAI-compatible chat completions API, because the
runner registers its model with Pi's `openai-completions` API.

## Durability

Pi Durable commits every model turn and every tool call's intent to
`$STATE_DIR/session.sqlite` before acting on it. Mount `/state` from outside
the container. If the container dies, start another with the same `/state` and
the same `REQUEST_ID`:

- the unfinished run continues;
- the question is not sent again as a new input;
- a `bash` command that was cut off is **not** run again. The model is told it
  "was interrupted and may have partially run" and decides what to do.

## Run it

```bash
docker build -t agentbox-agent agent/
docker run --rm \
  -e SESSION_TOKEN=<token from the gateway> -e GATEWAY_URL=http://<gateway>:8080 -e SESSION_ID=s1 \
  -v "$PWD/state:/state" -v "$PWD/workspace:/workspace" \
  agentbox-agent "add a README to this project"
```

## Test

`make agent-e2e` builds the image and runs it against the real gateway and a
scripted mock model (`test/mock-llm.mjs`), so no API key is needed. It checks a
normal run, that the provider only ever sees the real key, and that a container
killed in the middle of a tool call resumes correctly.

## Not done yet

- **Not run under gVisor.** Sandboxes still have no network, so this image has
  only run under plain Docker, which shares the host kernel.
- **Not run against a real model.** The mock returns a fixed script.
- **No MCP.** Pi Durable does not ship MCP support; regular Pi does.
- **One request per process.** The runner answers one prompt and exits.
- **Pi Durable is experimental** and its API changes between releases, so the
  three Pi packages are pinned to 1.8.0.
- **`/state` is a local directory.** Surviving the loss of a whole node needs
  it copied off the machine.
