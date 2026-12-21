# Private computers in shared sessions

A session holds the conversation. Participants can work with one coordinator
and read the same released answers. **Each computer belongs to one person in
one session.** Two people opening Computers in the same session see separate
lists. One person can run multiple computers. Starting with the same image
gives them the same software and separate files, processes and browser profiles.

The coordinator answers directly in the conversation. Expand the agent
count to see which specialists it called. In the workbench, open Computers
to see your own environment and connections. These phone examples use a
recorded response and a test computer.

| Shared conversation | Private computer |
| --- | --- |
| ![Expanded list of six specialists below a coordinator reply](../assets/private-computers/coordinator.png) | ![Computer tabs, machine size, connection actions and expiration](../assets/private-computers/computer.png) |

## Use a computer

1. Open **Computers** (the monitor in the session header, or in the session
   menu on a phone). Choose **New Computer**, a name, an approved
   image and, if available, a machine size. Start a separate computer for
   each account or task that needs isolation. To change the image or limits,
   start another computer. Save any needed work before stopping the first.
2. Open Terminal for an interactive shell. Open another terminal for a
   different process. **SSH Connection** gives a command for the local
   [SSH client](https://github.com/urmzd/humagen/blob/main/deploy/computer/ssh.md).
   Its host key identifies the computer. You still authenticate as its owner.
3. On a [desktop image](https://github.com/urmzd/humagen/tree/main/deploy/computer),
   open Desktop or Browser. Browser tabs select separate Chromium windows.
   They share one profile, focus and display. A sign-in on one window is
   available to all programs on that computer, including any approved agent
   command. Only sign in on a trusted image with an approved network policy.
4. Disconnecting leaves the computer running. Stop destroys the guest.
   The one-hour lifetime starts at creation. Limits are four computers per
   person per tenant and 32 per tenant. A service restart can end a lease
   earlier. There is no snapshot or automatic recovery.

## Work with an agent

Open a private side thread with a shell-enabled agent. Start a computer
there and opt into agent access. Give that agent the computer ID and ask it
to use the shell tool with the ID and a command such as `browser tabs` or
`browser snapshot`. Review the exact command before approving. An approved
shell command can read everything on that computer and start processes that
outlive the command. Use a fresh computer for work that needs fewer privileges.

The response goes to the private thread and its model provider. The room's
coordinator and other participants cannot attach to this computer. Return
only a summary you write and submit yourself. Never post a token, cookie,
screenshot containing credentials or shell history. Stop the computer to
end access. Stopping does not erase messages already sent to the model.

## What changed

| Earlier implementation | Decision |
| --- | --- |
| [#432](https://github.com/urmzd/humagen/pull/432) workbench, [#931](https://github.com/urmzd/humagen/pull/931) and [#969](https://github.com/urmzd/humagen/pull/969) panel layout | Reuse the pane and routes. The older Terminal shows session commands. Private PTYs live in Computers. Computer activity never enters the composer. Including queued legacy activity requires a choice. |
| [#334](https://github.com/urmzd/humagen/pull/334) Playwright connector | Keep it for workspace automation. The shared browser is unsuitable for personal sign-in and unavailable in side threads. Computer browser commands run in the guest. |
| [#486](https://github.com/urmzd/humagen/pull/486), [#761](https://github.com/urmzd/humagen/pull/761), [#762](https://github.com/urmzd/humagen/pull/762), [#783](https://github.com/urmzd/humagen/pull/783) images and environment configuration | Reuse approved images. Each live lease has its own identity, access checks and lifetime independent of turn sandboxes. |
| [#617](https://github.com/urmzd/humagen/pull/617) side threads and [#634](https://github.com/urmzd/humagen/pull/634) private answers | Retain private transcript protections. A shared inference context contains only room-visible material. A private computer requires explicit opt-in for agent use. |

## Deployment checks in order

1. Configure a contained SDK driver, approved image and optional
   [machine sizes](../reference/spec.md). The guest needs Python 3 for
   PTYs and the display helper for Desktop and Browser. The helper runs
   Chromium with its inner sandbox disabled. The isolated guest is the
   security boundary. Never point the helper at a host display.
2. Run the image smoke test and the live test below on a gVisor host with
   cgroup enforcement. The smoke test uses a cookie-protected loopback site.
   The live tests require the actual SDK driver and exercise the browser through a scripted model turn. Neither proves a production
   rollout or third-party authentication.
3. Route WebSocket upgrades and agent runs to the API process holding the
   lease. Use HTTPS and the exact public origin. The shared registry tracks
   quota and revocation across replicas. Handles cannot migrate. Check two
   users, two sessions, sign-out, revoked membership, stop and expiration
   against the deployed service. Policy checks run every five seconds.
4. Before allowing external sign-in, verify allowed and denied destinations
   with the deployed driver. The Docker driver currently lacks proxy egress.
   Keep network access closed on unsupported hosts. Test a disposable account,
   manual control, a model-requested browser action and an owner refusal.
   Check that a second computer and the room receive no account state.

```sh
docker build -t humagen-computer:review deploy/computer
HUMAGEN_COMPUTER_IMAGE=humagen-computer:review go test -race ./internal/httpapi ./internal/platform -run '^TestComputerLive(BrowserTurn)?$' -count=1 -v
```

The [environment RFC](../rfcs/0013-reusable-environments.md) still tracks
masked secret delivery, workload identity and private networking. The
[lanes RFC](../rfcs/0016-lanes-and-prompt-caching.md) still tracks automatic
lanes and prompt caching. Neither is a prerequisite for owner-only computers.
