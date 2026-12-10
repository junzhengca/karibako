# Guest bridge protocol

The supervisor and the guest's `karibako-guestbridge` share one `yamux` session over the `org.karibako.control` virtio-serial port. The supervisor is the `yamux` client and the guest bridge is the server. This page specifies the hello that versions that session. The protocol version is separate from the CLI version. The code is in `internal/bridgeproto`.

## Hello

When the guest's `yamux` server answers a ping, the supervisor opens the first stream of the session (stream ID 1) and sends an offer. The guest bridge answers on the same stream and both sides close it. The supervisor routes no SSH connections and accepts no service streams until the hello finishes.

Each side sends one frame:

| Field | Size | Value |
| --- | --- | --- |
| Magic | 16 bytes | `KARIBAKO-BRIDGE\n` |
| Length | 2 bytes | Big-endian payload length, 1 to 4096 |
| Payload | Length bytes | JSON: `{"version": 1, "capabilities": ["ssh", "services"]}` |

The maximum payload is 4096 bytes. A reader rejects a frame with a bad magic, a length of 0 or above 4096, a truncated payload, invalid JSON, or a version below 1. Readers ignore unknown JSON fields. The hello never carries secrets. Service requests still carry the per-sandbox token on each stream.

The offer lists the newest version and every capability the supervisor supports. The answer selects a version no higher than the offer and the offered capabilities that the guest also supports. The supervisor refuses an answer with a higher version or a capability it did not offer. It then stops the sandbox and reports the error in `supervisor.log`. After a successful hello the supervisor writes the negotiated version and capabilities to `supervisor.log`, for example `guest bridge protocol: version 1, capabilities [ssh services]`.

| Capability | Meaning |
| --- | --- |
| `ssh` | Every later stream the supervisor opens carries SSH to the guest's `127.0.0.1:22`. |
| `services` | Streams the guest opens start with `TOKEN\nNAME\n` and carry a granted host service request. |

## Compatibility

v0.2-beta and earlier have no hello. Their guest bridge forwards every supervisor stream, including stream 1, to `sshd`, and their supervisor opens SSH as stream 1.

| Supervisor | Guest bridge | Result |
| --- | --- | --- |
| Version 1 | Version 1 | The hello negotiates version 1 and the common capabilities. |
| Version 1 | v0.2-beta, from an existing sandbox or checkpoint | Stream 1 reaches `sshd`. An SSH banner, a closed stream or 10 seconds without an answer selects the legacy protocol, which has `ssh` and `services`. `supervisor.log` records `guest bridge protocol: legacy (guestbridge sent no hello)`. |
| v0.2-beta, still running after an upgrade | v0.2-beta | Unchanged. The new CLI reaches the running sandbox through the supervisor's SSH proxy and control endpoint. |
| v0.2-beta | Version 1 | The guest bridge waits up to 3 seconds for the first byte of stream 1. Anything other than the magic is forwarded to `sshd` with that byte, so the old supervisor's first SSH connection works. |

A later version adds capabilities or raises the version number and keeps this table's rows working. A guest bridge must not open a new kind of stream, and a supervisor must not send one, unless the hello negotiated it.
