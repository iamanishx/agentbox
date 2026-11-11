#!/usr/bin/env bash
# Measures the numbers the whole design depends on:
#   cold start, checkpoint time, snapshot size, restore time,
# and checks that a restored sandbox continues from where it was frozen.
#
# Times include polling with `runsc exec`, so treat them as accurate to
# roughly 100 ms, not to the millisecond.
source "$(dirname "$0")/lib.sh"

trap 'destroy bench-cold; destroy bench-warm' EXIT
destroy bench-cold; destroy bench-warm
rm -rf "$SNAP"; mkdir -p "$SNAP"
prepare_bundle

echo "== cold start"
t0=$(now_ms)
"${RUNSC[@]}" run --bundle="$BUNDLE" --detach bench-cold
until [[ -n $(state_of bench-cold) ]]; do sleep 0.02; done
cold_ms=$(( $(now_ms) - t0 ))

read -r token_before counter_before <<<"$(state_of bench-cold)"

echo "== checkpoint"
t0=$(now_ms)
"${RUNSC[@]}" checkpoint --image-path="$SNAP" bench-cold
checkpoint_ms=$(( $(now_ms) - t0 ))
"${RUNSC[@]}" delete --force bench-cold >/dev/null 2>&1 || true
snapshot_mb=$(du -sm "$SNAP" | cut -f1)

echo "== restore"
t0=$(now_ms)
"${RUNSC[@]}" restore --image-path="$SNAP" --bundle="$BUNDLE" --detach bench-warm
token_after="" counter_after=0
until [[ $token_after == "$token_before" && $counter_after -gt $counter_before ]]; do
  read -r token_after counter_after _ <<<"$(state_of bench-warm) 0 0"
  if (( $(now_ms) - t0 > 60000 )); then
    echo "FAIL: restored sandbox did not resume (token before=$token_before after=$token_after)" >&2
    exit 1
  fi
  sleep 0.02
done
restore_ms=$(( $(now_ms) - t0 ))

result=$(jq -nc \
  --arg date "$(date -Is)" --arg host "$(hostname)" --arg cpu "$(lscpu | sed -n 's/^Model name: *//p')" \
  --arg runsc "$(runsc --version | head -1)" --arg image "$IMAGE" \
  --argjson mem_mb "$MEM_MB" --argjson cold_ms "$cold_ms" --argjson checkpoint_ms "$checkpoint_ms" \
  --argjson restore_ms "$restore_ms" --argjson snapshot_mb "$snapshot_mb" \
  '{date:$date,host:$host,cpu:$cpu,runsc:$runsc,image:$image,workload_mem_mb:$mem_mb,
    cold_start_ms:$cold_ms,checkpoint_ms:$checkpoint_ms,restore_ms:$restore_ms,snapshot_mb:$snapshot_mb}')
mkdir -p "$HERE/results"
echo "$result" >> "$HERE/results/snapshot-bench.jsonl"

echo
echo "state survived restore: token $token_before, counter $counter_before -> $counter_after"
echo "$result" | jq .
echo "snapshot kept at $SNAP for 02-density.sh"
