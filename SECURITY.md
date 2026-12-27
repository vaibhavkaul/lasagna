# Security

## How machines connect to your main Mac

Your main Mac runs the Lasagna daemon. Other machines (nodes) join it: other Macs and Linux machines on your network, and cloud machines Lasagna makes or reaches over SSH. A node dials out to the main for control requests. Each forwarded TCP connection uses a separate authenticated stream over the same route.

### What is trusted

- **The main's daemon** and its state folder (`~/.lasagna`, readable by you only). It holds a small certificate authority of its own (`node-ca/`, ECDSA P-256, made the first time it's needed, both files 0600). Nothing else signs for it.
- **The invite.** `lasagna node invite` prints a one-time code (10 minutes) and the pin of that authority (its SHA-256), as `CODE.PIN`. Whoever has the invite can join once, so treat it like a password. The pin is what lets the new node recognize the main.
- **SSH to cloud machines.** The main reaches a cloud machine over SSH and hands it the invite on the SSH session's stdin, never on a command line, so it doesn't show in the box's process list. That SSH session is the channel the box trusts for the pin. (How the main checks the box's SSH host key is covered separately.)

### How each link is protected

- **Every node connection is TLS 1.3 with a certificate on both sides.** The main's server certificate comes from its authority. A node checks it against the pin from its invite, so nothing else can pose as the main, even something that took over the address or port the node dials. The node sends nothing (not the invite, not its token) until that check passes.
- **Joining.** The node makes its own key, sends a certificate request with the invite, and gets back a client certificate named for its node id (good for 30 days) and a token. Its key never leaves it (`~/.lasagna/node.pem`, 0600).
- **Connecting.** The main requires the node's client certificate, checks it was issued by its authority and is the node's current one, and also checks the node's token. Both must name the same node.
- **Renewing.** A connected node asks for a new certificate, signed in with its current one, when less than 10 days are left. A node offline until its certificate ends has to join again (cloud machines do this by themselves).
- **Revoking.** `lasagna node remove <name>`, destroying a cloud machine, or the same machine joining again makes the main refuse that node's certificate and token straight away.
- **What a node can reach.** Nodes reach a listener that serves joining, connecting, renewing and single-use streams for port forwards requested by the main. Never the rest of the daemon's API. It takes at most 64 connections at once, and a cloud relay carries at most 32 streams.
- **Port forwarding.** While open, the Mac app automatically binds a separate TCP port on `127.0.0.1` for each eligible service in active remote work, including work in the background. Discovery is limited to the work’s processes listening on `127.0.0.1` or `::1` on ports 1024 through 65535. The node checks the work, loopback listener, process ID and accepted socket before relaying traffic. The main accepts a return stream only from the current joined node with the single-use key it issued for that connection. Disconnecting the node or missing the Mac app heartbeat for 12 seconds invalidates the forward.
- **Local access.** Any process that can reach the Mac’s loopback port can send traffic, including writes. Lasagna passes the bytes through unchanged. It does not authenticate local clients, filter browser requests or enforce the API’s access rules. Keep the server’s own authentication enabled for sensitive data. A local development proxy that listens on the network can expose the forwarded service to others.
- **Cloud machines.** The way back from the box (an `ssh -R` forward, or `lasagna relay` over the SSH session) ends at a unix socket in the main's state folder. On the box it listens on a unix socket in `~/.lasagna` (a 0700 folder), so other users there can't reach it. Where the box's sshd won't forward a unix socket, the forward uses the loopback port 7434 instead, which other users on a shared box can reach or take first. The certificate checks above are what keep that safe.
- **Machines on your network.** A node joins and connects over TLS on the same port as the web UI. The port tells TLS from plain HTTP by the first byte.

### Older nodes

A node that joined before connections were encrypted keeps working over plain HTTP with its token alone. It's shown with a warning ("connects without encryption") in `lasagna node ls` and on the Machines page, and its daemon logs one too. Join it again (`lasagna node invite --name <name>` on the main, then the command on the node) to move it to TLS. A node without the newer Lasagna can't join a newer main: it's told to update. Cloud machines are moved over on their next Connect, which runs by itself when the main's daemon starts.

## Reporting a problem

Please open a private security advisory on the GitHub repository rather than a public issue.
