"""Stand-in for an agent runtime: loads memory, then proves it is alive.

It writes "<token> <counter>" to /tmp/state every 50 ms. The token is random
and lives only in memory, so if the same token shows up after a restore with
the counter still climbing, the process really resumed instead of restarting.
"""
import os
import secrets
import time

mem_mb = int(os.environ.get("MEM_MB", "200"))
ballast = bytearray(mem_mb << 20)
for i in range(0, len(ballast), 4096):  # touch every page so it is really resident
    ballast[i] = 1

token = secrets.token_hex(8)
counter = 0
while True:
    counter += 1
    with open("/tmp/state.tmp", "w") as f:
        f.write(f"{token} {counter}\n")
    os.replace("/tmp/state.tmp", "/tmp/state")
    time.sleep(0.05)
