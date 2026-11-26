#!/usr/bin/env bash
# Installs gVisor (runsc), Docker and jq on a fresh Ubuntu/Debian VM.
# Docker is only used to download and unpack the base image.
#
# gVisor is installed from the release archive, which holds runsc plus the
# gvisor-bin/ helper binaries that must sit next to it.
set -euo pipefail
[[ $EUID -eq 0 ]] || { echo "run as root" >&2; exit 1; }

export DEBIAN_FRONTEND=noninteractive NEEDRESTART_SUSPEND=1
apt-get update -q
apt-get install -y -q ca-certificates curl jq zstd
command -v docker >/dev/null || apt-get install -y -q docker.io

url=https://storage.googleapis.com/gvisor/releases/release/latest/$(uname -m)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
(cd "$tmp" && curl -fsSL -O "$url/gvisor.tar.zstd" -O "$url/gvisor.tar.zstd.sha512" && sha512sum -c gvisor.tar.zstd.sha512)
tar --zstd -xf "$tmp/gvisor.tar.zstd" -C /usr/local/bin

runsc --version
