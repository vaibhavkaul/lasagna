# Machines and build boxes

[Lasagna](../README.md) · [Join another computer](#more-machines) · [Cloud machines](#cloud-machines) · [Build boxes](#build-boxes) · [Security](../SECURITY.md)

A **Lasagna machine** runs a work and its agent. A **build box** runs build commands while the agent stays on its original machine. Only Claude Code works support build boxes.

## More machines

Open **Machines** in the sidebar to connect a second Mac or Linux host. Install the agent CLI and sign in on the machine where it will run.

<table>
  <tr>
    <td width="55%"><img src="images/machines-dark.png" alt="Machines: each Lasagna machine's CPU, memory, disk and room for more agents, and the build boxes"></td>
    <td width="45%"><img src="images/new-work-room-dark.png" alt="New work: pick which machine runs it, with each one's room"></td>
  </tr>
</table>

Machines (⇧⌘M) lists your **Lasagna machines** (this Mac and every joined one, with their installed agent CLIs) and your **build boxes**. A Lasagna machine shows its CPU, memory, disk and battery, what it's running, and roughly how many more agents it has room for. New work shows that room under each **Run on** choice. Agent availability and defaults are per machine.

To add one, set it up while you're sitting at it, then join it to your main Mac:

```sh
# on the new Mac: install and check it, then install any other agent CLI you want to use there
curl -fsSL https://raw.githubusercontent.com/vaibhavkaul/lasagna/main/install.sh | sh
lasagna setup

# on your main Mac: get a one-time join command (valid for 10 minutes)
lasagna node invite

# back on the new Mac: paste the command it printed
lasagna join 192.168.1.20:7433 3f9a1c2b7d04.Xq3v9Lk2bM0yH7tR1cWnPz8sDfGj4uAeKo6iVbYx5Nw
```

The part after the dot pins your main Mac's own certificate: the new Mac checks it before sending anything, and the two talk over TLS with a certificate each. See [SECURITY.md](../SECURITY.md).

- The new Mac dials out to the main one, so the main never needs its address. Its works appear on the main tagged `on mini`, live, and you drive them as if they were local: chat, terminal, approvals, diffs, completing.
- If it drops off, its works go grey and pick up again when it's back. Nothing on the main ever stops an agent there.
- Agents use the logins on the machine where they run. Sign in to Claude or another CLI in that machine's terminal; Lasagna does not manage sign-in for Codex, Muse or Antigravity. GitHub access uses that machine's `gh` login.
- `lasagna node ls` lists machines, `lasagna node remove <name>` cuts one off (its certificate and token stop working), and `lasagna join --leave` disconnects a machine from its side.
- A machine that joined before connections were encrypted keeps working, unencrypted, with a warning in `lasagna node ls` and Machines until you join it again (`lasagna node invite --name <name>`, then the command there). Cloud machines move over on their own.
- Machines shows each machine's version. When one is behind, **Update** runs `lasagna update` on it from here (the same as running it there: it restarts that machine's daemon, and its agents keep running), and **Update all** does every machine that's behind. One update runs at a time on a machine. A machine on a release from before this was added says to update it on that machine.
- **Move a work to another machine** with **Move to mini…** in the work's menu, while its agent is idle or ended. The destination must have the work's selected CLI installed. Its branches are pushed, the work is made again there with the same summary, tickets, docs, pin and build box (when that machine has the provider), on the same branches, and the selected agent starts with a note in its instruction file saying where the work came from. The copy it left is completed, its folder and worktrees kept. Uncommitted changes stop the move: commit them first. If the other machine already has a branch of the same name with commits that were never pushed, the move sheet shows them before anything happens, and **Replace its branch and move** keeps those commits on a local `lasagna/backup/<branch>-<date>-<time>` branch there, removes a stale worktree it's checked out in (unless that has uncommitted changes), and moves; nothing but the work's own branches is pushed. Both machines need the repos, and a Lasagna with this feature. Asking an agent to move its work and the end-of-turn approval are Claude-specific. A move that fails leaves the work where it was. A work moved to the main machine from a node waits there for you to start it.

### Cloud machines

<table>
  <tr>
    <td width="50%"><img src="images/cloud-machine-signin-dark.png" alt="Machines with the AWS machine al-dente selected: its setup stages, waiting on a GitHub sign-in with a device code to approve"></td>
    <td width="50%"><img src="images/new-machine-where-dark.png" alt="The New machine wizard asking where the machine should come from: Daytona, AWS or a box you can SSH to"><br><img src="images/new-work-cloud-dark.png" alt="New work on the sleeping machine zesty-orzo: it wakes in about 30s when you Create, and what it costs an hour while awake"></td>
  </tr>
</table>

A Lasagna machine doesn't have to be a Mac. It can be a box at Daytona, an EC2 instance in your AWS account, or any host in your `~/.ssh/config`, and this Mac sets it up for you.

In **Machines** (⇧⌘M), choose **New machine…** and select **A Lasagna machine**. For an SSH host, choose an alias from `~/.ssh/config` and confirm its key. For AWS, choose a profile from `~/.aws`, check its permissions, then choose the network, size, image and tags. To use a box you already have, choose **Make it a Lasagna machine…** on a build box or **Add existing sandbox…**.

On **Review**, select one or more of **Claude Code**, **Muse** and **Codex**. Choose the default for new work. Lasagna starts with this Mac's default when supported. Expand **Developer tools** to adjust the selection of mise and git-crypt, which starts with the tools detected on this Mac. Lasagna installs the selected software, tmux, git, gh and Lasagna, then connects back over SSH.

Sign in to GitHub and the default agent on the machine's page. Under **Agents on this machine**, install additional agents, sign in, or choose **Make default** for future work. **Refresh** picks up manual installations. New sessions open in Terminal so you can answer trust prompts. Switch to rich-text Chat from the work header or press ⌘T where supported.

For Muse and Codex, use the device code and approve in your browser. For Codex, first enable device code login in ChatGPT under **Settings → Security** or ask your workspace admin to enable it. For Claude, open the link and paste back the code. GitHub and Claude can also use a token. Your agent's login stays on that machine. If a step fails, use **Retry** to continue.

You can make the same choice in the terminal. These are three separate examples.

```sh
lasagna machine new daytona --vcpu 4 --memory 8 --agent muse
lasagna machine make daytona <box-id> --agent claude
lasagna machine add-ssh devbox --agent codex
```

Without `--agent`, Lasagna asks in an interactive terminal. Scripts default to Claude Code. Use `lasagna machine status <name> --wait` to follow setup. For example, for the SSH host above, run `lasagna machine signin devbox github`, approve the code, then run `lasagna machine signin devbox codex`. For Claude, use `lasagna machine signin <name> claude` followed by `lasagna machine claude-code <name> <code>`.

When a work moves to a machine without one of its repos, or its agent asks for one with `repo_add`, the machine clones it from its origin into its code folder (`~/work` on a cloud machine) with its own GitHub sign-in, installs the tools the repo's mise config names, and the work carries on. If this Mac's copy has `.env` files or a git-crypt key, the work then asks you whether to copy them there; nothing goes until you say yes. A machine with no GitHub sign-in is fine until it needs a repo.

By default a cloud machine sleeps 60 minutes after its last work goes idle (`lasagna machine sleep-after <name> <minutes>`) and stays up while any agent there is working or waiting on you. Opening or messaging one of its works, approving there, or starting a new one on it wakes it. `lasagna machine destroy <name>` tries to sign a running machine out of GitHub and its selected agent before deleting the box. For an SSH host, Lasagna forgets the host and leaves it running. The daemon API for this is in [docs/cloud-machines.md](cloud-machines.md).

## Build boxes

<p align="center">
  <img src="images/machines-box-dark.png" alt="Machines with the build box crispy-rigatoni selected: its size, prices, the works building on it, sync state, forwarded ports and installed tools" width="70%">
</p>

Need more room for builds? A **build box** is a machine at a cloud provider (Daytona for now) that only runs commands: no Claude, no Lasagna and no secrets on it. Claude stays on your Lasagna machine. Each box gets a pasta name, like `crispy-rigatoni`.

1. **Set up the provider.** In Machines, choose **Daytona** under Providers, paste an API key ("Get a key" opens the Daytona dashboard) and Save. Lasagna checks the key with Daytona, then keeps it in `~/.lasagna/providers`, readable only by you. A `DAYTONA_API_KEY` environment variable works too, and wins.
2. **Make a box.** Choose **+ New machine…**, where it comes from, and **A build box**:
   - which repos it's for;
   - what they need, read from their version files, `package.json`, Gradle and compose files;
   - how many vCPUs and how much memory, with a suggestion from the repos, the price per hour while it runs and per month while it's stopped (its disk);
   - its name: a pasta one is suggested, and the dice rolls another.

   Its tools install at first boot. That takes a few minutes, and the box shows each step ("installing java 21 (3/6)"). It's ready only once the install has finished and checked what it installed, which the box then lists. It stops itself after the idle time you pick.
3. **Watch it.** Select it to see its size, prices, cost so far and state. Start, Stop, Re-run setup, Resize and Destroy are there; while one is under way the box shows it with a spinner ("Deleting…") until the provider confirms.

   Providers can't resize a box, so **Resize…** replaces it: pick the new size with the same sliders and prices, and Lasagna makes a new box with the same repos, tools, Docker and auto-stop under a new pasta name, waits for its setup, moves every work building on the old box to it, then deletes the old one. If any step fails, the old box and its works stay as they were. The size the wizard suggests reads `gradle.properties` too: a repo that gives the Gradle daemon `-Xmx6g` and the Kotlin daemon `-Xmx12g` is offered 32 GiB, not 16.

4. **Build a work on it.** New work asks where **Builds run on**: This Mac (the default) or one of your boxes. The work's header has the same **Builds** chip to switch any time. Claude keeps running on this Mac; its heavy commands (Gradle, Maven, npm, pnpm, yarn, bun, tsc, jest, pytest, uv, poetry, deno, dotnet, go, cargo, make and the like) run on the box, and the chat marks each one **on crispy-rigatoni**. Machines > **Commands that run on the box** turns any of these off, adds your own (`just`, say) and resets to the defaults; the next command follows it. A repo can add programs of its own too: in `~/.lasagna/config.yaml`, give its entry under `repos:` a `build_box: {heavy: [buf]}`. A line that also needs this Mac (`npm test && git push`, or a path outside the work's worktrees) stays here, and Claude is told why so it can split it. Put `LASAGNA_LOCAL=1` in front of a command to keep it here.

   A stopped box wakes on the first command ("Waking crispy-rigatoni… (about 30s)"). The work's worktrees are kept in sync with [Mutagen](https://mutagen.io) (setup offers to install it), two ways, with this Mac's copy winning a conflict; `node_modules`, build output and `.env` files stay where they are. Servers a command starts on the box are forwarded to `localhost`, and the work's details and the box show them, with each sync's health. A box can't be stopped while a command runs on it. Lasagna keeps its own Mutagen sessions (`~/.lasagna/mutagen`) and ssh setup (`~/.lasagna/ssh`), and never touches yours.
