#!/usr/bin/env bash
# End-to-end check of the agent image under plain Docker:
#
#   container (Pi Durable) -> gateway -> mock LLM
#
# 1. A normal run: the agent calls the model through the gateway, runs a tool,
#    and answers. The provider must only ever see the real key.
# 2. A crash: the container is killed while a tool is running, then a new
#    container is started on the same state. It must finish the same request
#    without asking the question again.
#
# Needs docker, node and a built gateway (make build). No real LLM key is used.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
image=agentbox-agent:e2e
work=$(mktemp -d)
real_key="Bearer REAL-PROVIDER-KEY"

# Containers reach the host through the default bridge's gateway address.
bridge=$(docker network inspect bridge -f '{{(index .IPAM.Config 0).Gateway}}')
llm_port=7921 gw_port=7922 egress_port=7923

cleanup() {
	docker rm -f agentbox-e2e-crash >/dev/null 2>&1 || true
	kill "${mock_pid:-}" "${gw_pid:-}" 2>/dev/null || true
	# Files written by the container belong to its user; remove them from inside one.
	docker run --rm -u 0 -v "$work:/w" --entrypoint sh "$image" -c 'rm -rf /w/*' >/dev/null 2>&1 || true
	rm -rf "$work"
}
trap cleanup EXIT

fail() { echo "FAIL: $*" >&2; exit 1; }

echo "== build"
(cd "$repo" && make build >/dev/null)
docker build -q -t "$image" "$repo/agent" >/dev/null 2>&1

node "$here/mock-llm.mjs" "$llm_port" "$work/llm.log" >"$work/mock.out" 2>&1 &
mock_pid=$!
GATEWAY_ADMIN_TOKEN=adm LLM_UPSTREAM_URL="http://127.0.0.1:$llm_port" LLM_AUTH_VALUE="$real_key" \
	"$repo/bin/gateway" --listen="$bridge:$gw_port" --egress-listen="127.0.0.1:$egress_port" >"$work/gateway.out" 2>&1 &
gw_pid=$!
sleep 1

new_session() {
	curl -fsS -XPOST "http://$bridge:$gw_port/admin/sessions" -H 'Authorization: Bearer adm' -d "{\"id\":\"$1\"}" | jq -r .token
}

# run_agent <name> <session> <token> <detach flag or ""> <prompt>
run_agent() {
	local dir=$work/$2
	# The container runs as its own user, so it needs to be able to write here.
	[[ -d $dir ]] || { mkdir -p "$dir/state" "$dir/workspace" && chmod -R 777 "$dir"; }
	docker run ${4:+-d} --rm --name "$1" \
		-e SESSION_TOKEN="$3" -e GATEWAY_URL="http://$bridge:$gw_port" -e SESSION_ID="$2" \
		-v "$dir/state:/state" -v "$dir/workspace:/workspace" \
		"$image" "$5"
}

echo "== 1. normal run"
token=$(new_session s1)
answer=$(run_agent agentbox-e2e-run s1 "$token" "" "write a greeting file")
echo "   answer: $answer"
[[ $answer == *"hello from the sandbox"* ]] || fail "answer does not contain the tool output"
[[ $(cat "$work/s1/workspace/out.txt") == "hello from the sandbox" ]] || fail "tool did not write out.txt"
[[ $(jq -r .authorization "$work/llm.log" | sort -u) == "$real_key" ]] || fail "provider saw something other than the real key"
grep -q sbx_ "$work/llm.log" && fail "session token reached the provider"
echo "   provider saw only the real key in $(wc -l <"$work/llm.log") requests"

echo "== 2. kill the container mid-tool, then resume"
token=$(new_session s2)
: >"$work/llm.log"
run_agent agentbox-e2e-crash s2 "$token" detach "do the slow job" >/dev/null
for _ in $(seq 1 100); do
	grep -q started "$work/s2/workspace/progress.txt" 2>/dev/null && break
	sleep 0.2
done
grep -q started "$work/s2/workspace/progress.txt" || fail "slow tool never started"
docker kill agentbox-e2e-crash >/dev/null
echo "   killed while the tool was running, after $(wc -l <"$work/llm.log") model request(s)"

answer=$(run_agent agentbox-e2e-crash s2 "$token" "" "do the slow job")
echo "   answer after resume: $answer"
[[ -n $answer ]] || fail "no answer after resume"
[[ $(grep -c started "$work/s2/workspace/progress.txt") == 1 ]] || fail "the interrupted command was run again"
grep -q finished "$work/s2/workspace/progress.txt" && fail "the interrupted command was run again"
[[ $(jq -r 'select(.hasToolResult|not)' "$work/llm.log" | jq -s length) == 1 ]] || fail "the question was asked more than once"
echo "   resumed without re-running the command or re-asking the question"

echo "PASS"
