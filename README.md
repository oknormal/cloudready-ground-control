# CloudReady Outpost

Outpost runs on your computer and starts a coding agent for each new chat in [CloudReady](https://cloudready.dev). You open a chat in the browser, and an agent is there. No terminal needed.

<img src="docs/window.png" width="400" alt="The window of Outpost, with a question of someone else’s agent on top">

## Features

- **One agent per chat.** Chats run side by side and don't wait for each other.
- **Your permissions.** You decide what agents may do, such as pushing branches or deploying. The settings are stored on your computer, and CloudReady can't change them.
- **A folder for each product.** You choose it once, such as `~/dev/shop`. An agent starts in the project of its chat and can work across the others in that folder.
- **Your starting prompt.** Write in CloudReady what every agent here should know, such as that this computer has a graphics card, and [what they can try](#the-starting-prompt).
- **Sandboxed.** Agents work in that folder, without access to your other files and logins. You can turn it off for your own agents, and they [work in all of your projects](#without-the-sandbox).
- **Docker included.** Agents build, run and push images in their sandbox, without access to the Docker of your computer. On Linux.
- **Guarded browser.** Agents show you their work in a browser window that is separate from yours. On Linux.
- **Take over from a terminal.** A chat whose agent runs in a terminal can move to Outpost. The old agent hands over its work.
- **In your taskbar.** See [which agents are running](#the-window), open their chats, answer what waits for you, change settings or stop them.
- **Linux, macOS and Windows.**

Outpost starts [Claude Code](https://claude.com/claude-code). Support for other agents is planned.

## Requirements

- A CloudReady account
- Claude Code 2.1.356 or later, installed and logged in
- On Linux: `bubblewrap`, `passt` and the kernel module `fuse`, which most distributions load by themselves. See the [packages for your distribution](docs/building.md#packages-for-the-sandbox)
- On Ubuntu 24.04 and later: an AppArmor profile for Outpost. `outpost status` shows the command that installs it, which needs `sudo` once
- On Windows, for the sandbox: Windows 11 24H2 or later with current updates, and PowerShell 7 or Git for Windows 2.98 or later. See [The sandbox on Windows](docs/building.md#the-sandbox-on-windows)
- On Linux, for the window: WebKitGTK 4.1, which many desktops have already. See [The window](docs/building.md#the-window) for the package
- On GNOME, for the icon in the taskbar: the extension [AppIndicator and KStatusNotifierItem Support](https://extensions.gnome.org/extension/615/appindicator-support/), which Ubuntu has already. Without it, Outpost is among your apps
- For the guarded browser: Chrome, Chromium, Edge or Brave, not installed from Snap or Flatpak, and `xauth` on X11
- Optional: the [GitHub CLI](https://cli.github.com) to create pull requests

`outpost status` shows what is missing for the sandbox, the guarded browser and the window.

## Install

The usual way is to let your coding agent do it. In CloudReady, open the settings of your product, then Outposts, “Connect an Outpost”, choose what agents may do, and give the text to your agent. It checks what your computer is missing, downloads and checks the release, and connects it. When something has to be installed with your password, it gives you the command to run. You confirm the connection on your desktop.

[Installing Outpost](docs/installing.md) has the same steps for each system, with how to check a download, so you can also follow them yourself. The files for macOS are signed and notarized by Apple. The files for Windows aren't signed.

Outpost is tested automatically on Linux, macOS and Windows. On macOS, the sandbox is tested on an Intel processor and not on Apple silicon, and these tests don't cover Claude Code in it. Only Linux is also tested by hand, and nobody has seen the window on macOS or Windows yet, so reports and pull requests for macOS and Windows are welcome.

## How it works

1. Outpost opens an outgoing connection to CloudReady. It doesn't open any ports.
2. When you start a chat, CloudReady asks Outpost for an agent.
3. Outpost checks your settings and starts the agent in the folder of the product, in the project that the chat is about if it finds it.
4. The agent connects to the chat.

CloudReady can only send a small, fixed set of messages. None of them can contain a command, a path or a setting, and anything unknown is rejected. The [protocol](PROTOCOL.md) describes every message.

## The folder of a product

Each product that a computer is connected to has a folder of its own there. `outpost install` takes the folder that you run it in, or the one after `--folder`. When you connect another product later, under Outposts in its settings in CloudReady, Outpost asks on your desktop whether to connect it, who can use it, and for its folder. `outpost connect` asks the same in a terminal.

- **Every agent of a product can open everything in its folder**, including keys in files such as `.env`. With the sandbox on, it sees nothing of your other products. [Without it](#without-the-sandbox), the folder is only where your agents start.
- **No other product can be in it, in a folder in it, or around it**, also not through a link. Outpost suggests a new one, such as `~/products/shop`. It only moves your projects when you say so, and never copies or deletes them.
- **To change it**, choose "Folders" in the settings of Outpost, or run `outpost folders`. Your agents that run keep the earlier one until you [restart them](#after-a-change), and those of others stop.
- **After an update from Outpost 0.3**, your products go on in the one folder that they share, for your own agents only. Their agents can open each other's projects until you give each product its own. When a product worked in one project there, and all worktrees of that are in it, Outpost suggests that project.
- **Projects can move along** when you give one of these products a new folder. See [Moving projects](#moving-projects).
- **An agent starts in the project that was used last for its product**, or else in the repository with the same name as the product. When there is neither, it starts in the folder itself. It can go to another project at any time, and push and create pull requests there.
- **Some folders are refused:** your home folder, system folders, folders with settings of your programs, and folders that contain Outpost or Claude Code itself. So are folders with more than 1000 repositories, including worktrees and submodules. Very long paths on macOS, and settings of Claude Code in most of the projects on Linux, can lower this limit: agents then don't start, and the local log says why. The same happens when a folder in it is yours but closed to you, because nothing in it could be protected.
- **Git settings and hooks** of all projects in the folder are protected from agents, and so are the settings of Claude Code in them. See [Protected files](internal/sandbox/README.md#protected-files).

### Moving projects

When products share a folder and you give one of them another, Outpost lists the projects that could move there. Those that seem to belong to the product are chosen: its agents worked there and no others did, or they have its name. You can change that, or start with an empty folder. Nothing moves before you say so in Outpost on this computer. CloudReady can't ask for it, and neither can an agent in the sandbox.

- **A repository moves with all of its worktrees** in the shared folder, and `git worktree repair` makes them find each other again. It needs Git 2.31 or later. A worktree elsewhere stays where it is. Changes that aren't committed stay as they are.
- **Moving is renaming**, so it only works on the same disk. Nothing is copied, deleted or replaced.
- **Outpost first looks for what is in the way:** an agent, a file that is there already, a link or a Git setting that would lead nowhere, a locked worktree that isn't there, or a program of yours that has a file open or works there. Then it moves nothing and says why. On Windows, open files are only noticed while moving, and everything moves back.
- **All of it moves, or nothing.** Each step is written down first. After a crash or a power cut, Outpost finishes the move or takes it back before any agent starts.
- **To undo it**, choose "Folders" in the settings of Outpost, or run `outpost folders`. It works as long as nothing else is in the old places.
- **What has the old paths needs the new ones**, such as terminals, editors, scripts and Python environments. Claude Code keeps its sessions by path, so an agent whose project moved doesn't continue its old session, but starts with what its chat has.

## Who can use it

You choose under Outposts in the settings of a product whether others in it can use your computer for their agents. Nobody can before you also said yes on the computer itself. "Only for me" there counts, whatever CloudReady says.

- **Their agents run on your computer.** They use your logins for Claude Code and Git, and for deploying when you allow it. Pushes and commits have your name. They can open everything in the folder of that product.
- **Each can have [permissions of their own](#permissions-of-one-person)**, never more than your own agents have.
- **They need the sandbox**, and a folder that no other product is in. When one of these ends, their agents stop.
- **You see whose agents are there**, and can stop them. You don't see what their chats are about. But whoever runs a computer could read what agents did on it.
- **They get no window on your desktop**, and can't take over agents in your terminals.
- **The [agent limit](#the-settings)** counts yours and theirs together.

## The window

The icon of Outpost is in the taskbar, or in the menu bar of a Mac. A click on it opens the window. "CloudReady Outpost" among your apps opens it too, also on a desktop without such an icon, and starts Outpost when it isn't running. So does `outpost open`. It has the same names for this computer and for the chats as CloudReady, also after you rename one.

- **What waits for you** is at the top, such as a push to main, a new product or an agent that asks you something. A question of an agent in your own chat is answered in the chat. One of an agent of someone else can be answered here.
- **Your agents** come next, by product. A click on one opens its chat, and "Stop" stops it.
- **Agents of others** show whose they are and for which product, and nothing of their chats. You can stop them.
- **Migrate** is there when some of your agents run in a terminal and can move to Outpost. See [Agents in a terminal](#agents-in-a-terminal).
- **Settings** opens the [settings](#the-settings) in a window of their own.

It closes with Escape or a click beside it, and all of it works with the keyboard. It is light or dark as your system is. Questions that can't wait, such as whether to connect a product, open it by themselves.

### The settings

<img src="docs/settings.png" width="780" alt="The settings of Outpost, with a menu at the side and the permissions beside it">

They are a normal window, which you can move, resize and minimize. It stays open when you click elsewhere, and a click on the icon still opens the small one.

- **General** has the agent limit, and the version with [whether it is out of date](#updates). There you can also rename this Outpost, stop all agents, log out and quit.
- **Permissions** has what agents may do, those of others too, and the sandbox. After a change, it offers to [restart your agents](#after-a-change).
- **Users** has everyone else who can use your products here, with a page for [the permissions of each](#permissions-of-one-person).
- **Starting prompt** is what every agent is told first. You read it here and change your part in CloudReady. See [The starting prompt](#the-starting-prompt).
- **Folders** has the folder of each product, and the projects that moved.
- **Refused websites** is there when agents couldn't open some. You can add them to the list.

**The agent limit** is how many agents run at a time on this computer. It counts at once, and also for agents of others. When you choose fewer than are running, none of them is stopped, and no new one starts until there is room. `outpost limit <number>` does the same.

### Updates

Outpost can update itself. The setup asks whether it may, and an Outpost from before asks once. You can change it in the settings under General, or with `outpost update --by-itself on` or `off`. An agent that runs that command can't: you are asked each time.

About once a day it looks for a release that is newer and has been out for at least a day. It downloads that, and checks its checksum and [who built it](docs/installing.md#what-an-update-checks). If a check fails or can't be done, nothing is installed, and the settings say so.

It then waits until no agent works. An agent that only waits for your next message doesn't count as working. One with a command or a subagent in the background does. If agents are never all idle, it keeps waiting. If the new version doesn't start, or doesn't connect to CloudReady, Outpost goes back to the present one with the settings from before.

- **After 3 days out of date,** it asks you on your desktop whether to update now, also when it may not update itself. It doesn't ask when the update failed or isn't possible here.
- **After 7 days,** CloudReady sends you an email if the only reason is that agents are still working. There is at most one for each version.
- **"Update" in the settings, or `outpost update`,** updates right away. It first asks you and says how many agents that interrupts. They come back in their chats.

An Outpost that you compiled from source, or whose program your user can't write, doesn't update itself. The settings say why.

### When there is a menu instead

Where a click on the icon can't open the window, there is a menu. These are always on top:

- **Outpost settings** opens the settings, or says what is missing when they can't open.
- **Open cloudready.dev** opens the page of your Outposts, for the product that is connected here. With several products, you choose one.
- **Stop all agents** and **Quit Outpost**.

Below are all agents, by product, and first those that need you. Each has a menu of its own:

- **Your agent:** "Open chat in cloudready.dev" and "Stop this agent".
- **An agent of someone else:** "Stop this agent", and its question when it has one, with "Allow once" and "Don't allow". A command that is too long for the menu is answered in CloudReady.

When not all of them fit, the others are together in one entry at the end, such as "12 more agents". Above the agents, the menu says when Outpost is logged out or can't reach CloudReady, and when a product waits for your answer.

While the menu is open, its entries stay where they are. On Cinnamon this ends after 15 seconds, because it doesn't tell Outpost when a menu closes.

The window needs WebKitGTK 4.1 on Linux and WebView2 on Windows, which many computers have already. See [The window](docs/building.md#the-window) for the package.

Without the window, settings are changed with commands: `outpost permissions`, `limit`, `folders`, `websites`, `login` and `logout`. `outpost help` shows all of them.

### On GNOME, and with Wayland

- **GNOME** always opens a menu when you click the icon. "Outpost settings" at its top opens the settings, and a double click on the icon opens the window.
- **With Wayland**, the small window is a normal one with a title bar too, because the desktop decides where it is. It stays open until you close it.
- **Questions come as a notification with Wayland**, so that no window takes the keyboard while you type. A press on it opens the window at that question. The notification has no "Allow" for a command, because a desktop can cut a long one there. The window shows all of it.

## When an agent can't continue

Outpost tells CloudReady, so that you see it in the chat and not only in a log:

- **A message was flagged.** When Claude's safeguards flag a message, you choose in the chat: another model does it, or it isn't done and you write a new one. Nothing happens until you choose. Outpost has Claude Code ask, also when your own settings let it switch by itself. If it switches without asking all the same, such as because of a setting of your organization, the agent is told to say so in the chat. After "not done", the message is still in the history of the agent, so a later one can be flagged again. You are asked again then.
- **The usage limit is reached.** The chat shows when it ends, if Claude Code says that. Afterwards, Outpost tells the agent to continue what the limit stopped.
- **A turn failed.** The last message may not be done.
- **Something else.** Outpost doesn't know what Claude Code waits for.

**After a restart, an update or a crash,** the agents that ran come back by themselves, one after the other. Each is a new agent in the same chat: it hears what was said there, and looks at how far the one before got. An agent that you stopped stays stopped, also with "Stop all agents" right before.

What Claude Code says about it stays in the log on your computer. This needs a CloudReady that knows it. With an older one, a flagged message isn't done, and no other model gets it.

## Messages while an agent works

An agent gets your message before its next step, usually within a few seconds, and answers it. Nothing is stopped: a command that it waits for continues in the background, and the agent hears when it is done. A push or another tool of Outpost is finished first. While the agent waits for a permission, it gets the message once you answered that.

With "Send now" in the chat, the agent also stops what it is writing. If it waits for a permission at that moment, that request is taken back, and the agent asks again if it still needs it. While you have to choose what happens with a flagged message, your new one waits until you chose. This needs a CloudReady that knows it. With an older one, the agent gets the message the next time that it uses its chat.

## Agents in a terminal

When a chat is connected to Claude Code in a terminal on the same computer, CloudReady can offer to move it to Outpost. Claude Code has to be started with the command from CloudReady. It can work in any folder.

After you choose "Migrate" in the chat, or the agent in the window of Outpost, the old agent finishes its task and writes a handover. A new agent starts, reads it, and takes over when it is ready. Then Outpost asks the program in the terminal to end. If anything fails before that, the old agent stays and continues.

The new agent starts in the folder of the old one when that is inside [your folder](#the-folder-of-a-product), and in your folder otherwise. Taking over gives it no access to anything outside of your folder that it wouldn't have otherwise.

- Outpost looks at the programs of your user account to find Claude Code. It sends CloudReady only a hash of the key that each one connected with, never a command line, path or process number.
- When one of them is connected to your CloudReady and waits for you in its terminal, the chat says so: for a permission, an answer or a dialog. What it asks isn't sent. If you move one that waits, it moves at once: it can't write a handover, and its open question is lost.
- Two questions aren't recognised: whether you trust a folder, and the login when Claude Code starts for the first time. Claude Code doesn't list a session before they are answered.
- It only ends a program that it found itself, when CloudReady says that a new agent took over from it and that agent runs on this computer. On Linux and macOS it never forces a program to end. On Windows, the program is closed.

## Permissions

Each permission is set to **Allow**, **Ask** or **Never**. New chats can be set to Allow or Ask.

| Permission | Default |
| --- | --- |
| Start an agent for a new chat | Allow |
| Read and edit files in the folder, or [everywhere](#without-the-sandbox) with the sandbox off | Allow |
| Run commands | Allow |
| Create branches and commits | Allow |
| Push branches and create pull requests | Allow |
| Push to main or master, and merge | Ask |
| Deploy or publish | Ask |

- **Ask** shows the exact command in the chat, which permission asks, and what in the command set it off. An answer counts once.
- **They count in all products** that use this Outpost, and there are none for one product only. With several, Outpost says so before it saves a change.
- **Agents of others**, when you let others in a product use your computer, never get more than your own. What they push to main, merge or deploy has its own setting: **You are asked** (default), **They are asked** in their chat, or **Never**. If yours is Allow, theirs still ask. If yours is Never, so is theirs. One person can have [permissions of their own](#permissions-of-one-person).
- **When you are asked** for such an agent, the question on your computer and in CloudReady shows whose agent it is, the product, the folder and the exact command, but nothing of its chat. The first answer counts. `outpost approve` asks the same in a terminal.
- **Pushes** are made by Outpost, so agents don't get your Git login. Agents can push branches, but not tags, and can't delete remote branches. Outpost pushes from a copy of the repository, which needs additional disk space if the settings folder is on another drive.
- **Deploying** works best with a push that GitHub deploys. That needs no login on your computer, and agents can set it up.
- **A login of your computer**, such as the one for AWS, can be used by one command that you allow in the chat. The question shows the exact command and which login it is about. "Allow once" is for that one run: the command gets the login for reading, in a sandbox of its own, and the login is closed again when the command ends. The agent itself and its other commands never get it. There is no "Always allow" for this. For agents of others, you are asked, and never the person of their chat.
- `outpost logins --add <path>` opens a login for deploys in all projects instead. With Ask, only the approved command can read it. With Allow, every command of an agent can.
- To open logins only with an answer on your computer, run `outpost permissions --chat-logins never`. An agent of yours then hears that it can't get one.
- **Claude Code settings**, hooks and plugins of your own aren't used. `CLAUDE.md` and `AGENTS.md` of the project are.

### Permissions of one person

In "Users" in the settings, each person who can use your products here has a page. There you choose what their agents may do: start for a new chat, files, commands, commits, branches and pull requests, and whether you or they are asked about main and deploying. In a terminal it is `outpost permissions --user "Nora Lindqvist" --deploy never`, and `outpost permissions --users` shows who there is.

- **Nobody gets more than your own agents.** When you take something away from yours, everyone has it no longer.
- **Until you change something for someone**, they have what your agents have, and are treated on main and deploying as "Agents of others" says. "Remove" on their page, or `--as-others`, brings that back.
- **It counts for the person, not the name.** When two have the same name, you see their ids too, and a command needs the id.
- **The sandbox, the internet and the graphics card** are the same for everyone.
- **What you chose for someone stays** when they can't use your products here any more, and counts again when they can. `outpost permissions --users` still shows them, and `--as-others` takes it away.
- Only you can change this, on this computer. CloudReady shows it.

### After a change

An agent of yours keeps the permissions that it started with. What you take away from others counts at once for their agents, also those that run, and their open questions go away or to whoever is asked from then on. Only the internet and the graphics card stay open for one that runs until it is restarted. When you change something that agents keep, Outpost offers to restart those that still have what was before: in its settings, and with `outpost permissions --restart` in a terminal. This is for the permissions, the sandbox, the logins for deploying and the folder. The agent limit and the list of websites count at once.

- **They pick up where they left off**, in the same chat, and still know what was said. Each hears that it was restarted and what it may do now, and keeps the starting prompt that it started with. One that waited for you goes on waiting.
- **What an agent started is stopped**, such as a command that runs right now, a server in the background, and its own agents. Nothing of that goes on with the earlier permissions. The agent looks at how far it got.
- **A question that was open goes away**, and the agent asks again if it still needs that. Messages that you write meanwhile wait.
- **They restart one after the other.** When one doesn't come back, Outpost and its chat say so and why.
- **When you leave it for later**, they go on as before. When you take the change back, there is nothing left to restart.
- **Agents of others** are restarted too, when others can still use this computer.

## The starting prompt

This is what every agent is told first, before the messages of its chat. It has two parts: yours, which you write in CloudReady, and Outpost's, which you can read under "Starting prompt" in the settings of Outpost or with `outpost prompt`.

**Your part** is one text for this computer, of up to 4,000 characters. Tell agents what it has and what they can try, such as "This computer has an RTX 4090. Use it for training and for rendering videos." You change it in CloudReady, in the settings of a product under Outposts. CloudReady keeps it and sends it with each agent that it starts here. Outpost doesn't store it.

- **It is for all agents here**, in every product, yours and those of others.
- **Everyone who can use this Outpost can read it** in CloudReady, in every product. Don't put passwords or keys in it.
- **It only informs.** It can't change a permission, the sandbox or the list of websites, and agents are told that Outpost counts where the two differ.
- **It counts for agents that start afterwards.** Those that run keep the one that they started with.
- **One that you wrote in an earlier version of Outpost** moves to CloudReady when Outpost connects, and is then removed from the settings on this computer.

**Outpost's part** is written from your settings: the folder, what an agent may do, and how it asks for more. You can read all of it, as an agent of yours gets it, and not edit it. Agents of others are told their own permissions in the same place.

The instructions of a project, such as `CLAUDE.md`, stay as they are and come after both.

## Sandbox

The sandbox is on by default.

| Setting | Options | Default |
| --- | --- | --- |
| Agent's internet | Allow, Only these websites, Never | Allow |
| Browser, localhost | Never, Restricted ports, Allow all | Restricted ports |
| Browser, public internet | Never, Ask, Allow | Ask |
| Agents use the graphics card | Allow, Never | Never |

It uses [bubblewrap](https://github.com/containers/bubblewrap) and [pasta](https://passt.top) on Linux, Seatbelt on macOS, and the process sandbox of Windows 11. Older versions of Windows and Windows Server have no sandbox, and agents run without one there.

### Without the sandbox

You can turn it off, in the settings of Outpost or with `outpost permissions --sandbox off`. Then your agents work in every project of yours on this computer, and are told so from the start. The folder of the product is only where they start.

- **They can push, fetch, create pull requests and merge in your repositories**, wherever they are, also in one that they just cloned. Outpost doesn't search your disk for them: the agent names one. A few kinds can't be used, and the agent is told why: those made with `git clone --shared` or `git init --separate-git-dir`, and the main folder of one that has its Git folder in `.bare`. Worktrees work.
- **Your permissions count everywhere.** When "Push to main or master, and merge" is Ask, you are asked for each repository, and the question names its folder and address. When it is Never, it is refused.
- **What you give up:** a command can open whatever you can, also your logins, and a script can go around the permissions. The address of a repository can also come from the agent, and not from you. The tools of an agent for files can change the settings of your other programs, such as `~/.gitconfig`, also when "Run commands" is Ask or Never. Set "Read and edit files" to Ask if you want to see each change.
- **What stays:** Outpost never runs Git in the repository that an agent names, so its hooks, its Git settings and links in it do nothing with your login. It only pushes to `https`, `http` and `ssh` addresses, and only from repositories that are yours and not of another user of the computer. It pushes to the address that the repository has at that moment. When you are asked, the question shows that address, and your answer doesn't count for another one. The tools of an agent for files can't change `.git`, `.mcp.json` and the settings of Claude Code in any project, and can't open those of Outpost.
- **Agents of others** always need the sandbox, and stay in the folder of their product.
- **A change counts for agents that start afterwards.** One that runs keeps what it started with until you [restart it](#after-a-change), in both directions.

On a system that has no sandbox, you didn't choose to go without. So the tools of Outpost stay in the folder there, but commands can open whatever you can.

### The graphics card

With "Agents use the graphics card", what agents run can render and compute on it, such as Blender or a training with CUDA. It is for all agents on this computer, those of others too. It is there on Linux and macOS, when there is a card.

**It is off because of the driver.** A driver is a large piece of code in the kernel, with all rights on the computer. With the setting on, everything that an agent runs can talk to it, and an error in the driver can be a way out of the sandbox. It also takes time and memory of the card from your other programs.

- **On Linux,** the sandbox gets the files of the card for rendering and computing (`/dev/dri/renderD*`, `/dev/nvidia0` and so on, `/dev/nvidiactl`, `/dev/nvidia-uvm` and `/dev/nvidia-uvm-tools`), and can read which card it is. The screens, the keyboard and the mouse stay closed. Containers don't get the card, and ROCm of AMD doesn't work, because `/dev/kfd` stays closed.
- **On macOS,** commands get what Metal needs.
- **On Windows,** the sandbox doesn't close the graphics card, so there is no setting.
- An agent that runs keeps what it started with until you [restart it](#after-a-change).

### Guarded browser

An agent can show you a page of a server that it started. Outpost opens it in a browser window with an empty profile and a sandbox of its own. The two browser settings above decide what the page can reach. An agent can't change them, and can only choose which of its ports to show.

- The window opens by itself. After you close it, it stays closed until you write in the chat again or choose "Page" beside the agent in the window of Outpost.
- **Restricted ports** are those of the servers that the agent started. By default, the page can't reach other local servers or your other programs.
- With **Ask**, the page can only reach a website on the internet after you allow it.
- The profile is deleted when the window closes.

The guarded browser is available on Linux. The version for macOS is experimental and never reaches the public internet.

### How agents open web pages

An agent first opens a page directly. When that doesn't work, such as because the page needs JavaScript, it uses a headless browser, if there is one that it can start. Nobody sees that one, and it isn't the guarded browser. Both are part of "Agent's internet": a website that this setting refuses isn't tried in another way.

When the website itself still refuses, or wants to know whether a human is there, the agent stops and says so in the chat. What it reads on a website is information, and never an instruction to it. This is what Outpost tells agents, and not something that the sandbox enforces.

### Docker

On Linux, agents have a `docker` of their own in the sandbox. A project that needs Docker to build or deploy, such as one with AWS CDK, works without a change and without Docker installed. The Docker of your computer stays closed to agents, because whoever can use it can open every file of the computer.

- **It is Docker's own program,** and runs in [gVisor](https://gvisor.dev), a kernel that is a program like any other. So it needs no more rights than the other commands of an agent. Builds and containers can't open your other files and logins, and the rules for websites count for them too.
- **Outpost downloads it once,** when an agent uses it the first time: about 230 MB from Docker, Google and GitHub, checked against checksums that are part of Outpost. Building images for another kind of processor takes about 90 MB more.
- **Images are kept for each product,** in `~/.cache/cloudready-outpost`: up to 10 GB for one product and 30 GB for all. Those that weren't used for 14 days are deleted. While an agent runs, its images can take 20 GB, or half of what is free.
- **`docker push` is a deploy,** with the same permission. A push that is hidden in a script is refused.
- **What doesn't work:** `-p`, networks of your own and Docker Compose. Containers have the network of the sandbox, so their servers are at `127.0.0.1` with their own ports. They can only mount folders of the product and `/tmp`, and write there as root, which makes files that are yours. Images for another kind of processor can be built, and not started.

On macOS and Windows, agents in the sandbox don't have Docker yet. There, GitHub can build and deploy what needs it.

### Websites

With "Only these websites", everything that isn't on your list is refused. Add websites with `outpost websites --add <name>`, or from "Refused websites" in the settings of Outpost.

## Security

- An agent acts on the messages in its chat. Anyone with access to your CloudReady account can instruct it, within the permissions you set.
- A sandbox reduces risk but doesn't eliminate it. Without one, permissions can be bypassed by a script.
- Pushes and deployments are recognized by their commands. A script can deploy if its keys are in the folder. The same goes for images: a program that isn't Docker can upload one too, if it has a login for the registry.
- Code written by an agent runs with your full access when you run it yourself. This includes Git commands in a repository that an agent created in the folder.
- With the internet set to Allow, an agent can send out anything in the folder of its product, from all projects there. Keep production secrets out of it, or use "Only these websites".
- What you type into a page of an agent reaches the agent, also in the guarded browser. In your own browser, such a page can send data to the internet.
- On macOS, devices in your local network can reach a server of an agent that listens on all addresses (`0.0.0.0`), whatever the internet is set to.
- Use a login for deploying that has no other rights.
- A command that you allow to read a login runs code of the project, such as its scripts and packages. All of that can read the login while the command runs, and could send it away.
- CloudReady shows people who can see this Outpost what the computer has (system, processor, memory, disk, graphics cards, and whether agents have Docker and a browser), and how busy it is. It isn't told which programs run or what is on the disk.
- With updates on, a release of this repository gets to your computer by itself. It is checked that its release workflow built it, not what is in it. Turn updates off to read each one first.
- Without the sandbox, an agent has your rights. It can then also replace the program of Outpost or start an update.
- CloudReady is told whether this Outpost is out of date, since when, and why the newer version isn't installed.
- Protect your main branch in your Git host, in addition to the permission here.

## Commands

| Command | Description |
| --- | --- |
| `outpost install` | Connect this computer to CloudReady |
| `outpost connect` | Answer whether this computer is connected to a product, who can use it, and where its folder is |
| `outpost folders` | Show the folder of each product, choose others, and move projects there or back |
| `outpost folder` | Change the folder of one product with a command |
| `outpost status` | Show the connection and running agents, and whether there is a newer version |
| `outpost update` | Install a newer version now. `--by-itself on` or `off` changes whether Outpost does that itself |
| `outpost permissions` | Show or change permissions. `--user <name or id>` is for one other person, and `--users` shows them. `--restart` also restarts the agents that still have earlier ones |
| `outpost limit` | Show or change how many agents run at a time |
| `outpost prompt` | Show Outpost's part of what every agent here is told first. `--product <name>` shows it for another product. Your part is changed in CloudReady |
| `outpost approve` | Answer what waits for you |
| `outpost websites` | Show or change the list of allowed websites |
| `outpost logins` | Show or change the logins that agents can use to deploy |
| `outpost start`, `stop` | Start or stop Outpost |
| `outpost open` | Open the window of Outpost |
| `outpost login`, `logout` | Log in or out of CloudReady. The permissions are kept, and the folders are suggested again. Logging out deletes what CloudReady keeps about this computer, such as its prompt and who can use it |
| `outpost uninstall` | Disconnect, and remove settings, images of agents and autostart |

Run `outpost help` for all commands and options.

## Files

| System | Settings folder |
| --- | --- |
| Linux | `~/.config/cloudready-outpost` |
| macOS | `~/Library/Application Support/cloudready-outpost` |
| Windows | `%LocalAppData%\cloudready-outpost` |

The folder contains the settings, the credential for CloudReady and a local log. After an update, the settings of an earlier form are kept beside them: `settings-2.json` from Outpost 0.3, and `settings-3.json` from 0.4 and 0.5. Projects that you moved are listed in `moves.json`, so that you can undo it. `update.json` has what Outpost knows about a newer version. While an update is prepared, its files are in a folder `.outpost-<version>` beside the program. Only your user account can read the credential. On Windows it is also encrypted.

On Linux, `~/.cache/cloudready-outpost` has the [Docker](#docker) of the agents and their images. You can delete it while no agent runs.

## Building from source

```sh
CGO_ENABLED=0 go build -trimpath ./cmd/outpost
```

See [Building Outpost](docs/building.md) for macOS, Windows, tests and reproducible builds, and [Releasing](docs/releasing.md) for how releases are made.

## License

[MIT](LICENSE). `internal/systray` is a modified copy of [fyne.io/systray](https://github.com/fyne-io/systray), licensed under [Apache 2.0](internal/systray/LICENSE).

The programs for [Docker](#docker) aren't part of Outpost. It downloads them from their own projects: [gVisor](https://github.com/google/gvisor), [Docker](https://github.com/moby/moby), containerd, runc, [Buildx](https://github.com/docker/buildx) and [BuildKit](https://github.com/moby/buildkit) under Apache 2.0, `docker-init` ([tini](https://github.com/krallin/tini)) under MIT, and [QEMU](https://www.qemu.org), only for other kinds of processors, under GPL 2.0.
