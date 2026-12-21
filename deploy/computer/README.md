# Private computer image

Build this workload from the repository root. Register the resulting image
through the workspace's approved registry and select it when starting a
computer. The image must be pinned by digest on the sandbox host. The SDK
starts the container with a read-only root, writable `/tmp` and `/work`,
and runs commands as the workload user. There is no host display mount,
published port or remote desktop service to configure.

```sh
docker build -t humagen-computer:review deploy/computer
docker run --rm -i --init --network=none --read-only \
  --tmpfs /tmp:rw,nosuid,nodev,size=256m \
  --tmpfs /work:rw,uid=65532,gid=65532,size=100m \
  --cap-drop ALL --security-opt=no-new-privileges \
  humagen-computer:review timeout 90 python3 - < deploy/computer/smoke.py
```

This local test uses a loopback fixture. It exercises the workload programs
directly. Also verify the actual isolation driver, image limits, session
authorization and WebSocket path before enabling a deployment.

## Working on the display

Opening Desktop or Browser starts Xvfb on `:99` with an Openbox window
manager and an xterm. A terminal or SSH shell on this computer can open
graphical applications on the same display. The viewer sends pointer and
keyboard events and receives 1280 by 800 JPEG frames at up to eight frames
per second. The keyboard uses the X server's US layout. Disconnecting the
viewer leaves the display running for the computer's lifetime.

Each Browser tab selects its own Chromium window. Up to eight workbench
browser windows can be bound at once. They share a single Chromium profile,
display and focus on **this computer only**. Closing a browser window does
not log out of sites. The desktop and all shells on that computer have access
to the same files, signed-in state and browser control endpoint. Start a
different computer for a different trust boundary. An image without the
display helper can still support the terminal if it provides Python 3.

## Browser commands

An authorized private agent command or the owner at a terminal can also
operate the browser. The first command starts it if needed. Replace the
example address with a reachable, approved destination. Egress still
depends on the isolation driver and effective policy.

```sh
browser open https://example.org/
browser tabs
browser snapshot
browser type '#query' 'example'
browser click 'button[type=submit]'
browser screenshot /work/result.png
```

Use `browser --tab ID snapshot` to select a particular page by the ID
printed by `browser tabs`. The default is Chromium's first page in the list.
Navigation and page updates can finish after a command returns. Snapshot
prints up to 16,000 characters of page text. Downloads go to `/work`.
A screenshot file alone does not send an image to a model.

## Isolation

The workload is the trust boundary. Chromium runs with its internal sandbox
disabled because this guest cannot create privileged namespaces. Use only
an approved contained runtime and trusted sites. Renderer code compromise
could affect this entire computer. Chromium's debugging socket listens on
guest loopback. Never publish it or forward it through previews. Never put
secrets in command arguments or expose another person's accounts on this
computer. All commands in the computer can interact with its windows,
including during sign-in. Use a human-only computer for private credentials.
The display and profile live under `/tmp`. Stopping the computer destroys
them, and a workload restart can also lose them.
