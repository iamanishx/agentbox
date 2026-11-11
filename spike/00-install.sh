#!/usr/bin/env bash
# Installs gVisor (runsc), Docker and jq on a fresh Ubuntu/Debian VM.
# Docker is only used to download and unpack the base image.
set -euo pipefail
[[ $EUID -eq 0 ]] || { echo "run as root" >&2; exit 1; }

apt-get update
apt-get install -y ca-certificates curl gnupg jq docker.io

curl -fsSL https://gvisor.dev/archive.key | gpg --dearmor -o /usr/share/keyrings/gvisor-archive-keyring.gpg
echo "deb [arch=$(dpkg --print-architecture) signed-by=/usr/share/keyrings/gvisor-archive-keyring.gpg] https://storage.googleapis.com/gvisor/releases release main" \
  > /etc/apt/sources.list.d/gvisor.list
apt-get update
apt-get install -y runsc

runsc --version
