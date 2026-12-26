# sandbox

Runs an agent and its commands with access to one folder, which can have many projects in it.

| | Linux | macOS | Windows |
| --- | --- | --- | --- |
| Implementation | bubblewrap, pasta | Seatbelt | Process security environments |
| Sandboxed | The agent and its commands | Its commands | The agent and its commands |
| Other local servers | Blocked | Reachable | Blocked |

Without it, the agent isn't in a box at all. See [Without the sandbox](../../README.md#without-the-sandbox) for what still holds then.

## Usage

- Call `sandbox.Hook()` first in `main`, and build with `CGO_ENABLED=0` on Linux.
- Create a box with `New`, get the command with `Agent`, and call `Start`, `Wait` and `Close`.
- `Start` verifies the sandbox and returns an error if it doesn't hold.
- `Box.Prefix()` is the shell prefix that runs a command inside the sandbox. It isn't needed on Windows.
- `Config.Open` makes paths and variables available to all commands. `Config.Once` makes them available to one approved command.
- `Box.Lend` runs one approved command with a login, in a sandbox of its own. See [A login for one command](#a-login-for-one-command).
- `OUTPOST_PORTS` contains the ports for servers that the person should see. `Box.Dial` connects to them, and [browser](../browser/README.md) shows them in a window.
- On Linux and Windows, these ports are only open on the computer with `Allow`. On Windows they are at `127.0.0.2`, see `Limits.Address`, and without `Allow` there are none.

## Protected files

Git and Claude Code run programs that the files of a project name. An agent that could change those files would get out of the sandbox the next time that somebody uses Git there. So these are read-only for it, in every project of the folder:

| Where | What |
| --- | --- |
| Each repository, also bare ones and submodules | `.git/config`, `.git/config.worktree`, `.git/hooks`, `.git/commondir` |
| Each worktree | Its `.git` file, and `commondir`, `gitdir` and `config.worktree` in the repository |
| The folder itself, and each project | The files of `Config.Protect`, such as `.mcp.json` and `.claude/settings.json` |

[repositories](../repositories) finds the projects when an agent starts, at any depth. It doesn't look into `node_modules` and doesn't follow links. With more than 1000 repositories, when the search takes longer than 15 seconds, or when a folder of yours can't be opened, the agent isn't started. Closed folders of other users are skipped, and on Windows all closed folders. A worktree whose repository is outside of the folder gets access to that Git folder too, when both name each other. A `.git` that leads anywhere else opens nothing.

Git doesn't write to `config`: it writes to `config.lock` and renames it. A read-only file isn't enough because of that, as a process that has `config.lock` open keeps it open as the new `config`. So the names that Git uses on the way are closed too:

- On Linux, `.git` and `.claude` are shown through a small file system, [fence](fence), which refuses changes by name. It is always between the agent and these names, so there is no moment without protection when Git changes its settings outside of the sandbox. `objects`, `lfs` and `refs` are mounted directly, because they are used the most.
- On macOS and Windows, the rules are for paths, and include these names.

On Linux, single files in the folder of a project, such as `.mcp.json` and the `.git` file of a worktree, are read-only mounts. Linux removes such a mount when somebody outside of the sandbox replaces the file. The mount is made again right away, which took up to 2 milliseconds in tests. A process that waits for this moment can open the file and write to it, also later. A process that made a mount namespace of its own never gets the new mount, so it can write to the file from then on. `Box.Appeared` lists files that were replaced.

## A login for one command

`Config.Open` and `Config.Once` are for what the person opened before the agent started. `Box.Lend` opens a login later, for one command, and nothing else of the agent gets it. The agent gets a text to run in place of the command, which counts once and for one minute. Where the command would start, a new sandbox is made instead:

| | Linux | macOS | Windows |
| --- | --- | --- | --- |
| What was allowed is written down | In the memory of Outpost | In the memory of Outpost | In a file that no sandbox can open |
| The command runs in | A second sandbox, with a network of its own | A second set of rules | A third environment |
| The login | Mounted for reading, only there | A copy, deleted at the end | Opened for reading, only there |
| What the command leaves running | Ends with the sandbox | Is ended, except what cut itself loose | Ends with the environment |

- The home folder is empty but for the login, and so is the folder for temporary files. Both are deleted at the end.
- It starts in the folder that was approved. When another folder is there by then, it doesn't run.
- It has the variables of Outpost and not those of the agent, and no input.
- The command ends when the agent stops it, and with the agent.
- The rules for websites and protected files are the same as for other commands.
- All code of the project that the command runs can read the login while it runs. The agent can change that code until then.
- Programs can't renew the login. Some fail then, such as `aws` when it has to store a new session.
- On macOS, a process that cut itself loose from the command can go on without the login. The parts for macOS and Windows have tests, which haven't run on such a computer yet.

## Docker

With `Config.Docker`, commands on Linux have a `docker` of their own. The socket of the computer's Docker stays closed. See [docker](../docker/docker.go) for how it works.

- The daemon is that of Docker, unchanged. It runs in gVisor, which is a program in the box of the commands, without root, `/dev/kvm` or a new right. What it asks a kernel for, gVisor answers. For the computer it is one more command of the agent.
- gVisor gets only the folder of the agent, `/tmp`, and its own files. So these are all that a container can open, whatever its options are, and protected files stay protected.
- Containers and builds have the network of the commands, with the same filter.
- A small server is between the commands and the daemon. It refuses a push by a command that wasn't recognized as a deploy, whatever the client is called. A container with all rights can pass it, and so can any program that speaks to a registry by itself. Without a login, neither gets far.
- A login from `docker login` ends with the command that it is in. It is never in a container or an image.
- Images are saved for the next agent of the product in one file. Commands of the agent can change that file, so a command with a login trusts what the agent built, as it trusts the code in the folder.
- A command of `Box.Lend` has a daemon of its own, with the images that were saved last. It saves none.

## Graphics card

`Config.Graphics` opens the graphics card for the agent and its commands, also for one of `Box.Lend`. `Graphics` says whether there is one, and whether the sandbox closes it without that.

The driver is then within reach of everything in the box. It is a large part of the kernel, and an error in it can be a way out. So it is only open when the person wants that.

- On Linux, the box has the files that rendering and computing need: `/dev/dri/renderD*`, `/dev/nvidia` with a number, `/dev/nvidiactl`, `/dev/nvidia-uvm` and `/dev/nvidia-uvm-tools`. Those that also set what a screen shows stay closed: `/dev/dri/card*` and `/dev/nvidia-modeset`. Of `/sys`, it has the few files that say which card it is, for reading.
- On Linux, Docker in the box has no card.
- On macOS, commands can connect to the driver and to the service that compiles for Metal.
- On Windows, nothing closes the card but the limit for everything that draws, without which many programs don't start.

## Network

| Mode | Commands | Agent |
| --- | --- | --- |
| `Allow` | Internet | Internet |
| `Listed` | Allowed websites, through a filter | Allowed websites and its own services |
| `Never` | Localhost only | Internet, or only its own services with `Own` |

On Linux, `Listed` uses a network namespace with only localhost. The filter listens on a Unix socket that is mounted into the sandbox. See [filter](../filter/README.md).

## Linux

Requires bubblewrap, pasta and `/dev/fuse`. `Problems` returns what is missing, with the command that fixes it.

## Windows

Requires:

- Windows 11, version 24H2 or later, with the updates of October 2026 or later. No administrator rights are needed. On other versions, including Windows Server 2025, `New` returns `ErrNone`.
- PowerShell 7, or Git for Windows 2.98 or later. Earlier versions of Git Bash don't start in this sandbox. Windows PowerShell 5 starts without its commands.

The agent and its commands are in two separate environments. The agent finds this program in place of `bash`, `git`, `pwsh`, `powershell` and `cmd`, and it passes each command to the environment of the commands. The original shells are blocked for the agent. [psec](psec) calls the Windows functions that [MXC](https://github.com/microsoft/mxc) is built on. MXC itself and its telemetry aren't used.

## Limitations

- Everything in the folder is readable, in all of its projects.
- Code in the folder isn't sandboxed when it is run outside of the agent. This includes tests, build scripts, and hooks that are part of the code, such as with `core.hooksPath`, or settings that `include.path` takes from it.
- A command can prepare a rebase in `.git` that runs programs when somebody continues it with `git rebase --continue`.
- Repositories and worktrees that the agent makes are its own, and it can change their settings. Git runs what is in them, also for whoever uses it there later. When such a repository is inside another one and is added to it as a submodule, `git status` in the outer one is enough.
- Repositories that somebody else makes or clones into the folder while an agent runs aren't protected from that agent. They are from the next one on. The same goes for a `.git` or `.claude` that somebody deletes and makes again, such as by switching branches. `Box.Appeared` lists what is in it. On Linux, this doesn't include worktrees of a repository that was there: their files in the repository are protected, but the `.git` file of the worktree isn't.
- When a protected file is a link, what it leads to can be changed if it is in the folder. In the folder of a project, such as for `.mcp.json` or `.git`, the link itself can be replaced on Linux. `Box.Appeared` lists such files, whether they were changed or not.
- On Linux, some programs outside of the sandbox write a new version of a protected file under another name and then rename it, such as `sed -i`. An agent that opens or links the file before that can still write to it afterwards. The names that Git uses are closed.
- On Linux, the sandbox has only one user. So a container can write into a mounted folder as root, which makes files that are yours, and not as another user. Volumes of Docker have all users.
- On Linux, file locks in `.git` and `.claude` only count within one sandbox. The lock files of Git work everywhere.
- `/etc`, `/usr` and `/opt` are readable. On Windows, so are `C:\Windows`, the names of installed programs, and the programs in `PATH`.
- `git config` and `git push -u` fail in protected repositories. `git worktree remove` fails for worktrees that were there when the agent started.
- With `Allow`, other devices on the local network are reachable, except on Windows.
- On Linux, local addresses are blocked as they were when the agent started. With `Allow`, addresses that the computer gets later, such as from a VPN, and its link-local IPv6 addresses are reachable.
- On macOS, the agent process isn't sandboxed, and other local servers are reachable.
- On macOS, a server that listens on all addresses (`0.0.0.0`) is reachable from the local network, also with `Never`. Seatbelt can't distinguish it from `127.0.0.1`. Bind servers to `127.0.0.1`.
- If a protected file such as `.mcp.json` doesn't exist at the start, commands can create it on Linux, and `Box.Appeared` lists it. This doesn't apply to files in `.git`, or in a `.claude` that exists. On Windows, commands can create `.claude/settings.json` when there is no `.claude`. On macOS they can't.
- On macOS and Windows, only the settings of worktrees that exist at the start are protected.
- On Linux, at most 6000 mounts are made. With settings of Claude Code in most projects, fewer than 1000 repositories can be too much. The agent isn't started then.
- On macOS, the size of the rules is limited. With very long paths, a folder with fewer than 1000 repositories can be too much. The agent isn't started then.
- On Linux, commands that change many files in `.git` outside of `objects`, `lfs` and `refs` are slower, because of the file system in between.
- On Windows, programs other than Git that replace a protected file can write to a name of their own first, which isn't closed.
- On Windows, nobody can rename or delete the projects, worktrees and repositories in the folder while an agent runs.
- On Windows, Git Bash up to 2.98.0-rc1 crashes in about 1 of 100 starts in the sandbox, before it runs anything. This is a [bug in its runtime](https://github.com/git-for-windows/msys2-runtime/pull/155), fixed for later versions. Outpost starts the shell of a command again when this happens. It can't do this for a `sh` that another program starts, such as Git for an alias, a hook, or a repository on the same computer. `git clone ../other` then fails with "Could not read from remote repository", and works when it is run again.
- On Windows, a `sh` or `bash` always crashes when a program that isn't part of Git Bash starts it, such as Git, Node.js or PowerShell, and its output goes to a file. For example, `git clone ../other 2>log` fails, and `git clone ../other 2>&1 | cat >log` works.
- On Windows, programs that connect to a blocked local server wait until they time out.
- On Windows, no server of the computer can be opened to the agent: `New` returns an error for `Config.Local`. A filter can lead the agent to one, see `Config.Own`.

## Ubuntu

Ubuntu restricts sandboxes with AppArmor. `Problems` detects this and returns the command that installs a profile for the path of the running program. It only blames AppArmor when the try was refused a permission. A try that failed in another way is made once more, and then `Problems` gives what it said, without a command. Don't turn off the restriction for the whole system instead: that isn't sufficient on versions with a profile for bubblewrap.

The profile of the `passt` package only lets pasta start programs in `/usr/bin` and `/bin`, so pasta starts Outpost through `bash`.

With the installed profile, the pasta that Outpost starts runs under a profile that allows everything, instead of the one of the `passt` package. Otherwise Outpost couldn't end it. pasta still restricts itself.

## Tests

```sh
go test ./internal/sandbox
```

The Linux tests require bubblewrap and pasta, the Windows tests a supported version, and are skipped otherwise. The automatic tests for macOS run on macOS 15 with an Intel processor. The sandbox hasn't been tested on Apple silicon. `main_test.go` lists the environment variables.
