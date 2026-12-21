# Connect a local terminal

Install the helper from the checked-out release on your own machine.

```sh
go install ./cmd/humagen-ssh
export HUMAGEN_URL=https://your-humagen-server.example
```

Use the exact public URL of the console. The client accepts HTTPS or loopback
HTTP for local development. It refuses redirects. Authenticate as the same
person who created the computer, with one of the following.

- Where the deployment accepts a person's bearer token, supply it through
  `HUMAGEN_TOKEN` using your local credential manager.
- For a cookie-based session, set `HUMAGEN_COOKIE_FILE` to the path of a
  private file (mode 0600) containing the Cookie header value for **only**
  that trusted Humagen origin. The file contains a sign-in credential.
  Keep it out of the computer, chat and source control. Remove it after use.
- A loopback development deployment with dev auth needs neither.

Choose **SSH Connection** on your computer and copy its command. The last
argument is the public key pinned to the live computer. The command cannot
authenticate another participant. Supply an optional single quoted command
to run it without a PTY, for example:

```sh
humagen-ssh SESSION_ID COMPUTER_ID PUBLIC_KEY
humagen-ssh SESSION_ID COMPUTER_ID PUBLIC_KEY 'pwd'
```

Do not put credentials in command arguments. The helper verifies the
computer's Ed25519 host key over an authenticated WebSocket. It never connects
to the host's SSH service. Each connection opens one interactive shell or
runs one command inside the workload through the SDK. Forwarding, arbitrary
users, environment requests and subsystems such as SFTP are refused.
External editors that depend on these features require separate support.

The workload needs Python 3, a PTY and `/bin/sh`. The supplied computer image
includes these. Up to four SSH connections and eight console terminal tabs
can use one computer, subject to its overall stream limit. They have separate
shells and a common filesystem on this computer. Commands and output stay
out of the conversation. Only use trusted images since their programs can
read this computer's files and send control sequences to your terminal.

An SSH disconnect closes that shell or command. Switching console tabs or
losing a console connection leaves the web shell running. Reopening its tab
reattaches and replays the last 64 KiB. Closing an attached terminal tab
explicitly ends its shell. Background jobs can outlive their shell inside
the lease. Stop the computer to terminate every process. Session access
changes and lease expiry invalidate connections. A new computer gets a new
host key.
