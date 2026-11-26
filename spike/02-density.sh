#!/usr/bin/env bash
# Restores N sandboxes from the snapshot made by 01-snapshot-bench.sh and
# reports how much host memory each one costs. Usage: 02-density.sh [N]
source "$(dirname "$0")/lib.sh"

N=${1:-20}
[[ -n $(ls -A "$SNAP" 2>/dev/null) ]] || { echo "no snapshot in $SNAP, run 01-snapshot-bench.sh first" >&2; exit 1; }

# runsc resolves container IDs by prefix, so "dense-1" would be ambiguous once
# "dense-10" exists. Fixed-width IDs avoid that.
id() { printf 'dense-%05d' "$1"; }
cleanup() { for i in $(seq 1 "$N"); do destroy "$(id "$i")"; done; }
trap cleanup EXIT
cleanup

avail_mb() { awk '/MemAvailable/ {print int($2/1024)}' /proc/meminfo; }

before=$(avail_mb)
t0=$(now_ms)
for i in $(seq 1 "$N"); do
  "${RUNSC[@]}" restore --image-path="$SNAP" --bundle="$BUNDLE" --detach "$(id "$i")"
done
for i in $(seq 1 "$N"); do
  until [[ -n $(state_of "$(id "$i")") ]]; do sleep 0.05; done
done
total_ms=$(( $(now_ms) - t0 ))
sleep 2   # let memory settle
after=$(avail_mb)

used=$(( before - after ))
result=$(jq -nc --arg date "$(date -Is)" --arg host "$(hostname)" \
  --argjson n "$N" --argjson mem_mb "$MEM_MB" --argjson total_ms "$total_ms" \
  --argjson used_mb "$used" --argjson host_avail_mb "$before" \
  '{date:$date,host:$host,sandboxes:$n,workload_mem_mb:$mem_mb,restore_all_ms:$total_ms,
    host_mem_used_mb:$used_mb,mb_per_sandbox:($used_mb/$n|floor),
    est_capacity:(if $used_mb > 0 then ($host_avail_mb*$n/$used_mb|floor) else null end)}')
mkdir -p "$HERE/results"
echo "$result" >> "$HERE/results/density.jsonl"
echo "$result" | jq .
