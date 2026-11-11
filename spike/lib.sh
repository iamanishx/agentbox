# Shared setup for the spike scripts. Source it, do not run it.
set -euo pipefail
[[ $EUID -eq 0 ]] || { echo "run as root" >&2; exit 1; }

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
WORK=${WORK:-/var/lib/agentbox-spike}
IMAGE=${IMAGE:-python:3.12-slim}
MEM_MB=${MEM_MB:-200}          # memory the workload holds, to make snapshots realistic
BUNDLE=$WORK/bundle
SNAP=$WORK/snapshot

# network=none: no egress at all, the safe setting until the egress proxy exists.
# overlay2=root:memory: file writes live in memory and are saved with the checkpoint.
RUNSC=(runsc --root="$WORK/state" --network=none --platform=systrap --overlay2=root:memory)

now_ms() { date +%s%3N; }

# Prints "<token> <counter>" from inside a sandbox, or nothing if not ready.
state_of() { "${RUNSC[@]}" exec "$1" cat /tmp/state 2>/dev/null || true; }

destroy() {
  "${RUNSC[@]}" kill "$1" KILL >/dev/null 2>&1 || true
  "${RUNSC[@]}" delete --force "$1" >/dev/null 2>&1 || true
}

prepare_bundle() {
  mkdir -p "$WORK/state" "$BUNDLE"
  if [[ ! -d $WORK/rootfs/usr ]]; then
    echo "unpacking $IMAGE ..."
    mkdir -p "$WORK/rootfs"
    cid=$(docker create "$IMAGE")
    docker export "$cid" | tar -x -C "$WORK/rootfs"
    docker rm "$cid" >/dev/null
  fi
  cp "$HERE/workload.py" "$WORK/rootfs/workload.py"

  (cd "$BUNDLE" && rm -f config.json && runsc spec -- python3 /workload.py)
  jq --arg root "$WORK/rootfs" --arg mem "MEM_MB=$MEM_MB" '
      .process.terminal = false
    | .process.env += [$mem]
    | .root.path = $root
    | .root.readonly = false' "$BUNDLE/config.json" > "$BUNDLE/config.json.new"
  mv "$BUNDLE/config.json.new" "$BUNDLE/config.json"
}
