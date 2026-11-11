# First cell: k3s on Hetzner

Not yet run end to end. Interface names and IPs are examples.

One cluster, each VM has a role:

- **Servers** run Kubernetes (API server, etcd) and the agentbox control
  services. Use 3 for production so one can fail; 1 is fine while prototyping.
  Start the first with `--cluster-init` so more can join later.
- **Sandbox workers** join as k3s agents with a taint, so only DaemonSets
  (node-agent, log shipper) run there. Sandboxes are created by the node-agent
  and are not pods.

## Setup

1. Create a Hetzner private network (`10.0.0.0/16`), attach every VM, and add
   a firewall: SSH and 6443 only from your IP, everything allowed inside the
   private network.

2. First server:

   ```bash
   curl -sfL https://get.k3s.io | sh -s - server \
     --cluster-init --node-ip=10.0.0.2 --flannel-iface=enp7s0 --tls-san=10.0.0.2
   cat /var/lib/rancher/k3s/server/node-token
   ```

3. More servers (later):

   ```bash
   curl -sfL https://get.k3s.io | K3S_TOKEN=<token> sh -s - server \
     --server https://10.0.0.2:6443 --node-ip=10.0.0.3 --flannel-iface=enp7s0
   ```

4. Sandbox workers:

   ```bash
   curl -sfL https://get.k3s.io | K3S_URL=https://10.0.0.2:6443 K3S_TOKEN=<token> sh -s - agent \
     --node-ip=10.0.0.5 --flannel-iface=enp7s0 \
     --node-label role=sandbox --node-taint sandbox=true:NoSchedule
   ./spike/00-install.sh    # gVisor
   ```

Check the private interface name with `ip a` (often `enp7s0` or `ens10`).
