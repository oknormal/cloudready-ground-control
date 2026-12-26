# Protocol

This document describes all messages between CloudReady and Outpost. CloudReady can send these requests to a computer:

| Message | What it asks for |
| --- | --- |
| [`start`](#start) | Start an agent for a chat |
| [`stop`](#stop) | Stop an agent that Outpost started |
| [`interrupt`](#interrupt) | Tell an agent that the person sent it a message to read now |
| [`notify`](#notify) | Tell an agent that the person sent it any other message |
| [`end`](#end) | End the agent in a terminal that an agent of Outpost took over from |
| [`answer`](#answer) | Pass on what the person said to a permission request |
| [`choose`](#choose) | Pass on what the person chose after Claude's safeguards flagged a message |
| [`key`](#key) | Give an agent that is here a new key for its chat |
| [`name`](#name) | Call the chat something else in Outpost |
| [`products`](#products) | Say which products this computer is connected to. A new one makes Outpost ask the person there |
| [`called`](#called) | Call the computer something else in Outpost |
| [`show`](#show) | Only from a CloudReady before protocol 6: open the setting for the number of agents, for the person to change it there |

**No message to an Outpost has a command, a path or a permission, and none changes a setting.** What CloudReady sends is ids, a key for the chat, yes or no, one of two choices, names to show, whether a product is paused, who can use it, and the starting prompt. The folder of a product and the permissions are looked up on the computer, and only change there. Outpost says by itself which agents run, so there is no message that asks for it.

**The starting prompt is text for one agent, as its first message is.** The person who runs the computer writes it in CloudReady, which keeps it and sends it with each [`start`](#start). It informs the agent and allows it nothing: what an agent may do is checked by Outpost, whatever the text says.

**The only program that CloudReady can have ended, apart from the agents of Outpost, is a Claude Code in a terminal** that is connected to this same CloudReady, and only after an agent was started to take over from it. [`end`](#end) says what Outpost checks before that.

**Agents of others only run here after the person at this computer said yes to that, on the computer itself.** One person runs a computer: who connected it. The people of a product can use it for their own agents when that person shares it. Outpost keeps that yes in its own settings, and checks all of this before such an agent starts, whatever CloudReady sends:

1. The person at this computer agreed to agents of others for this product.
2. The product has a folder of its own, and no other product is in that folder, in a folder in it, or in one around it, also not through a link.
3. The sandbox is on. When it doesn't work, the agent doesn't start.
4. It is known who runs this computer, and CloudReady says the same.

An agent of someone else can open everything in the folder of that product, and uses the logins of this computer for Claude Code and Git, and those for deploying when that is allowed. Outpost never gets the title, the id or the content of a chat of someone else. See [`start`](#start). But who runs the computer can read what such an agent wrote on it, in the files and in the sessions that Claude Code keeps.

This doesn't make an agent harmless. An agent acts on what is said in its chat, and that comes through CloudReady. Whoever controls the account or the server can have it do what its permissions allow, and can answer its permission requests. They can also start agents in the name of others, for a product where the person at this computer said yes to those.

**Contents:** [Connection](#the-connection) · [What is refused](#what-is-refused) · [From CloudReady](#from-cloudready) · [From the computer](#from-the-computer) · [Losing the connection](#losing-the-connection) · [Versions](#versions) · [Setting up](#setting-up) · [Logging in again](#logging-in-again) · [Opening a chat](#opening-a-chat) · [In the code](#in-the-code)

## The connection

Outpost makes one outgoing connection over HTTPS, and opens no port. The address of CloudReady is in its own settings, and never comes from a message.

1. It sends a [`hello`](#hello) to `POST /api/outpost/connection`, with `Authorization: Bearer <credential>`.
2. The answer has status 200 and the type `text/event-stream`, and stays open. Each event is one line, `data: `, with a message as JSON, and then an empty line. There are no names or ids of events.
3. The first message is [`connected`](#connected), with an id for this connection.
4. Everything else that the computer says goes to `POST /api/outpost/connection/<that id>`, one message in each request, as `application/json`. The credential is needed there too: the id opens nothing.

The computer sends its messages one after another, in the order in which things happened.

### Signs of life

- **CloudReady** writes a comment, `: keep-alive`, every 15 seconds.
- **The computer** sends [`alive`](#alive) when it has sent nothing for 20 seconds.
- Whoever hears nothing for 45 seconds takes the connection for dead. The computer connects again, and CloudReady closes it and shows the computer as not reachable.

### What the status says

| Status | On | What Outpost does |
| --- | --- | --- |
| 200, 204 | | It arrived |
| 400, 413 | A message | It was refused. Writes that in the log, and doesn't send it again |
| 401 | Both | Not logged in any more. Stops its agents, deletes the credential, and doesn't try again |
| 404 | A message | This connection is over. Connects again |
| 409 | `hello` | Another [version](#versions) |
| 429 | Both | Too much. Waits as long as `Retry-After` says, or else a minute |
| Anything else, or no answer | A message | Sends the same again after a pause, for as long as the connection is there |
| Anything else, or no answer | `hello` | [Tries again](#losing-the-connection) |

When someone presses "Disconnect" in CloudReady, the server closes the connection. The computer tries to connect again about a second later, gets 401, and stops its agents. When the connection was lost before in the last minute, that try can come [later](#losing-the-connection). There is no message for it. A computer that is offline then hears it when it is back, and until then its agents have only lost their chats.

**One connection for each computer.** A new one takes the place of the one before, which CloudReady closes. When something in the `hello` changes, such as a permission, Outpost connects anew with another `hello`. Its agents don't notice. When only its products are different, it sends [`products`](#products-1). How busy it is says [`usage`](#usage).

## What is refused

Both sides refuse a message when any of this is true. Then nothing in it counts:

- Its `type` isn't in this document, or belongs to the other side
- It has a field that isn't here. `path` in a `start` isn't ignored: the whole message is refused
- A field is missing or `null`. Only `reason`, `resets` and the `prompt` of a `hello` can be missing, and only where it says so. Where they are, they aren't empty
- A value doesn't fit, or it is too large

Outpost writes in its log that it refused something, and of what type, but not what was in it: that could be a key. The connection stays. CloudReady answers with 400.

| Kind of value | What fits |
| --- | --- |
| Id | 1 to 64 of `A-Z a-z 0-9 _` |
| Key | 32 to 64 of `a-z 0-9` |
| `lasts` | Milliseconds from when it arrives, 1 to 3,600,000. Not a time, because clocks can be wrong |
| Line | Text without line breaks, control characters, or characters that turn the writing direction. Someone could fake a second line in a question with those |
| A message from CloudReady | At most 64 KB |
| A message from the computer | At most 128 KB |

Lengths are in characters (Unicode code points), not in bytes. **A name is only ever shown.** It is never part of a command, a path or an address, with one exception: Outpost suggests a new folder for a product, such as `~/products/lumen-shop`. It takes only the letters and digits of the name for that, and makes the folder only when the person at the computer agrees to it.

## From CloudReady

### `connected`

The first message on every connection.

```json
{
  "type": "connected",
  "connection": "connection_7k2mq9xw4hvb3n8rt5pd",
  "name": "office-desktop",
  "runner": "person_7c2xk9wd4hn8rpzvb3tq",
  "promptKept": true
}
```

| Field | |
| --- | --- |
| `connection` | Id. Goes in the address for the computer's messages |
| `name` | What the computer is called in CloudReady. Line, 1 to 200 characters |
| `runner` | Id of the person who runs this computer: the one of the account that it is connected to |
| `promptKept` | Whether CloudReady keeps the [starting prompt](#start) of this computer, also when that is empty |

**With `promptKept`, Outpost deletes the starting prompt that it kept itself before protocol 6** from its settings. Until then it is in each [`hello`](#hello).

**Outpost keeps the first `runner` that it hears** after a setup, a login, or the update to a version that knows this. When a later one is somebody else, no agent starts until the person logs out and in again, and the log says why. After a login with another account, all agreements about agents of others are over.

### `products`

All products that this computer is connected to. It comes after each `connected`, and each time that something in it changes.

```json
{
  "type": "products",
  "products": [
    {
      "id": "prod_w5h9kx3nq7tb2mdz8vfr",
      "name": "CloudReady",
      "others": "everyone",
      "people": 2,
      "work": "open",
      "users": [
        { "id": "person_n4hq8zk2vw7xb5tm9rdc", "name": "Nora Lindqvist" },
        { "id": "person_z8tk3xw6hq2mv9nb4rdc", "name": "Omar Haddad" }
      ]
    },
    {
      "id": "prod_k2m7tq9xw4hvb3n8rzcd",
      "name": "Lumen Shop",
      "others": "people",
      "people": 1,
      "work": "paused",
      "users": [{ "id": "person_n4hq8zk2vw7xb5tm9rdc", "name": "Nora Lindqvist" }]
    },
    { "id": "prod_q8zt4nw6kx3hv9mb2rfc", "name": "Home server", "others": "none", "people": 0, "work": "stopped", "users": [] }
  ]
}
```

| Field | |
| --- | --- |
| `id`, `name` | Of the product. The name is a line of 1 to 200 characters |
| `others` | Who else should be able to use the computer for it, as the person who runs it chose in CloudReady: `none`, `people` for single people, or `everyone` in the product, also who joins later |
| `people` | How many that are now, 0 to 100,000. It is for the question, and says whether `users` has all of them |
| `work` | Whether new agents of this product start on this computer: `open`, `paused`, or `stopped`. With `paused`, those that are here continue, and with `stopped` they were stopped too. The person who runs the computer sets it in CloudReady |
| `users` | Who the `people` are, at most 200: `id`, and `name`, a line of 1 to 200 characters. It is for giving single people permissions of their own on the computer. An id always means the same person, and a name can change. Someone who isn't named any more keeps the permissions that were chosen for them, so that no message gives anyone more |

**`work` is only shown here.** CloudReady is what holds back the starts, so that it also counts with an earlier version of Outpost, and while the computer isn't connected.

At most 50. **Being in this list opens nothing.** For a new product, and when `others` isn't `none` any more, Outpost asks the person at this computer. Only their yes there counts, and closing the question isn't a yes. They can also agree to the product and not to agents of others: that counts, whatever CloudReady says. Then they choose the folder of the product: a new, empty one, or one that is there and has no other product in it or around it. Until then no agent starts for it.

A product that isn't in the list any more is disconnected. Its agents here stop, and what was agreed to about it is forgotten. Its folder stays as it is.

After the update to the version of Outpost that knows this, the first list is taken over without a question, for the products that this computer had agents for already. Those go on in the one folder that all of them shared, and only for the person who runs the computer.

### `start`

Start an agent for a chat.

```json
{
  "type": "start",
  "start": "start_q4z8nw2kfy7cx5hb9mtj",
  "chat": "chat_m3vb7tq2xk9wd4hn8rpz",
  "name": "Agent interactions",
  "product": { "id": "prod_w5h9kx3nq7tb2mdz8vfr", "name": "CloudReady" },
  "key": "3f9a1c7e5b2d4860af13c92e7b6d5048",
  "lasts": 600000,
  "takes": "",
  "by": { "id": "person_7c2xk9wd4hn8rpzvb3tq", "name": "Sam Rivera" },
  "own": true,
  "prompt": "This computer has an RTX 4090.\nUse it for training and for rendering videos."
}
```

| Field | |
| --- | --- |
| `start` | Id of this start. Every later message about the agent has it |
| `chat` | Id of the chat, to open it in the browser. With `own` false, an id that was made for this start alone and opens nothing |
| `name` | What Outpost calls the chat. Line, 0 to 200 characters. Empty while nothing was said in it, and always with `own` false |
| `product` | `id` and `name`, a line of 1 to 200 characters. The computer knows the folder of the product, and picks where in it the agent starts |
| `key` | Connects one agent to this chat, once. Outpost makes the address of the MCP server from it: `/mcp/<key>` at its own CloudReady |
| `lasts` | How long the key works when nobody uses it |
| `takes` | The agent in a terminal that this one takes over from: 64 of `0-9 a-f`, one of those in [`terminals`](#terminals). Empty when there is none, and always with `own` false. It can work outside of the folder |
| `by` | The person of the chat: `id`, and `name`, a line of 1 to 200 characters |
| `own` | Whether that is the person who runs this computer |
| `prompt` | The starting prompt of the computer. Empty when there is none |

**The starting prompt** is what the person who runs the computer wrote for all agents on it, such as what it has and what they can try. CloudReady keeps it, and sends it with every `start`, also for agents of others. It has 0 to 4,000 characters. It can have line breaks (`\n`) and tabs, and no other control characters, so a `\r` is refused too. What is too long is refused on both sides, and never cut.

Outpost gives it to this agent, after what Outpost itself tells it, and marked as words of that person. It doesn't keep it in its settings, in what it remembers of starts, or in its log. An agent has the one of its `start` for as long as it is there, also when Outpost starts its program again, such as for other permissions. After Outpost itself was started again, the agents that were there are `cut-off`, and a new `start` has the prompt anew.

**Outpost doesn't believe `own`.** It compares `by` with the `runner` that it keeps. When both don't say the same, nothing starts, and the start gets `failed` with `not-shared`.

**An agent of someone else** has `own` false:

```json
{
  "type": "start",
  "start": "start_b2wd9hk4xz7qm5tv8nrc",
  "chat": "other_v8nq3tz6xk2wm9hb4rdc",
  "name": "",
  "product": { "id": "prod_w5h9kx3nq7tb2mdz8vfr", "name": "CloudReady" },
  "by": { "id": "person_n4hq8zk2vw7xb5tm9rdc", "name": "Nora Lindqvist" },
  "own": false,
  "key": "5a0e9c27d4b1436f8e72b0c5d9f3a618",
  "lasts": 600000,
  "takes": "",
  "prompt": ""
}
```

- The menu and the log call it "Nora Lindqvist's agent". They have no title and no id of the chat, because Outpost doesn't get either.
- It only starts when [all that is said above](#protocol) is true. Otherwise it gets `failed` with `not-shared`. It stops as soon as that isn't true any more, such as when the sandbox is turned off or the product gets another folder.
- It never may more than an agent of the person who runs the computer. Pushing to main, merging and deploying are always asked about, or never allowed: see `othersMay` in the [`hello`](#hello).
- It can't open a window on this computer, and it can't take over from an agent in a terminal.
- It counts for the number of agents that can be there at a time, like all others.

**The same `start` can arrive twice, and starts one agent.** CloudReady sends it again on each new connection until it has heard an `agent` message about it. The `key` can be another one then.

- Outpost remembers the ids of starts for 24 hours, also after it was started again.
- When it knows the id, it starts nothing and says again how that agent is doing. While the agent waits for approval, it takes the newer key. One that was there when Outpost ended or crashed is `cut-off`.
- **A chat has one agent.** A `start` with another id, for a chat whose agent is still there, starts nothing. It gets `failed` with `other`. To replace an agent, CloudReady sends `stop` first, and `start` after it has heard `stopped`.

**With `takes`, the new agent starts in the folder that the one in the terminal is in, when that is in the folder of the product, and otherwise in the folder of the product itself.** Taking over gives it no access to anything outside of that folder. The one in the terminal continues until an [`end`](#end) comes. When the computer doesn't have it on its list any more, nothing starts, and the start gets `failed` with `other`. When new chats are set to Ask, the desktop asks before this one starts as well.

```json
{
  "type": "start",
  "start": "start_n6tk3hx9vq2wz8bm4rdf",
  "chat": "chat_z5mb8rx3kw7qt2hn9vdc",
  "name": "Faster payment queue",
  "product": { "id": "prod_w5h9kx3nq7tb2mdz8vfr", "name": "CloudReady" },
  "key": "e82b5d0c7f4149a6b3d81c60f7a295e4",
  "lasts": 600000,
  "takes": "a5b8ad99093d6d25d05606a8cf13af974719bb6753971c2740836753eeed4a04",
  "by": { "id": "person_7c2xk9wd4hn8rpzvb3tq", "name": "Sam Rivera" },
  "own": true,
  "prompt": ""
}
```

### `stop`

Stop the agent of a start. Also when it still waits for approval: then nobody has to answer that any more.

```json
{ "type": "stop", "start": "start_q4z8nw2kfy7cx5hb9mtj" }
```

The computer says `stopped`, also when it doesn't know that start. When the agent had ended before, it says again how.

### `interrupt`

The person sent the agent of this start a message to read now, while it does something else than listen to its chat.

```json
{ "type": "interrupt", "start": "start_q4z8nw2kfy7cx5hb9mtj" }
```

**What the person said isn't in it.** Outpost tells the agent to listen to its chat, always in the same words, and the agent gets the message there. Claude Code gets that as a message with the priority `now`:

- A command that runs is moved to the background, where it continues. The agent hears when it is done. A subagent or a tool of Outpost continues in the same way.
- What Claude is writing ends there.
- An open [`ask`](#ask) is taken back with a [`withdraw`](#withdraw), and what it was about isn't done. The agent can ask again.

Several of them interrupt the agent once, until it listens again. One is ignored when there is no such agent here, when the agent listens already, and while the person has to choose something for a [`needs`](#needs) of the kind `safeguard`: Claude Code would take that question back. The agent gets the message the next time that it listens or uses its chat.

There is no answer to it.

### `notify`

The person sent the agent of this start any other message, while it does something else than listen to its chat.

```json
{ "type": "notify", "start": "start_q4z8nw2kfy7cx5hb9mtj" }
```

**What the person said isn't in it either.** It stops nothing. Claude Code gets a message with the priority `next`, always in the same words, and Claude reads that before its next step:

- A command or a subagent that the agent waits for is moved to the background, where it continues. So is one that it begins before it listens. What a subagent waits for stays as it is.
- A tool of Outpost, such as a push, is done first. Claude Code can't move those.
- An open [`ask`](#ask) stays open. The agent hears of the message once that is answered.

Several of them tell the agent once, until it listens again. One is ignored when there is no such agent here and when the agent listens already. While the person has to choose something for a [`needs`](#needs) of the kind `safeguard`, it waits until they chose.

There is no answer to it.

### `end`

The agent of this start has taken over, so the one in the terminal can end.

```json
{ "type": "end", "start": "start_n6tk3hx9vq2wz8bm4rdf" }
```

It names the start and nothing else. Which program that is about, the computer knows from the `takes` of that start. Outpost ends the program only when all of this is true:

1. It found the program by itself, and it is on the list of its last look.
2. The agent of this start is `running`, and its `start` named that program in `takes`.
3. It is checked again right before: the same process with the same start time, of the same user, which is Claude Code and has the key with that hash on its command line.

On Linux and macOS, the program gets SIGTERM. Claude Code then closes its session, ends the commands that it left running, and gives the terminal back. The session can be continued with `claude --resume`. Windows has no such signal, so the process is closed there, without a chance to do any of that. A program that is still there after 10 seconds is left alone: nothing is ever forced.

The computer answers with [`ended`](#ended).

### `answer`

What was said to an [`ask`](#ask) in CloudReady: by the person of the chat, or by who runs the computer when the `ask` has `to` with `runner`. CloudReady refuses an answer of anybody else.

```json
{ "type": "answer", "request": "request_t6mw3zq8xb5kv9hn2rdf", "allow": true }
```

It counts for that one request, once. It can't change the command, and there is no way to allow something for longer. An answer to a request that isn't open is ignored. When the `ask` was answered in Outpost already, Outpost says with [`answered`](#answered) again what counted.

### `choose`

What the person chose for a [`needs`](#needs) of the kind `safeguard`, in the chat.

```json
{ "type": "choose", "request": "request_r5tz8mk2wq7xb4nc9hvd", "choice": "switch-model" }
```

| `choice` | |
| --- | --- |
| `switch-model` | The other model that Claude Code offers does the message, and the session stays on it |
| `keep-model` | The message isn't done. The person can write another one |

It counts for that one request, once, and only for a `safeguard`. Any other is ignored. Outpost passes the choice to Claude Code as it is. It never chooses by itself, however long nobody answers, and it doesn't send the message again or change it.

After `keep-model`, the flagged message stays in the history of the agent, and Outpost tells the agent to listen to its chat again. Claude's safeguards can flag that as well. Then there is another `needs`, and the person chooses again.

### `key`

The answer to a [`new-key`](#new-key).

```json
{ "type": "key", "start": "start_q4z8nw2kfy7cx5hb9mtj", "key": "91d6f0b3a85c4e27904b7de1f62ac358", "lasts": 600000 }
```

One that nobody asked for is ignored.

### `name`

The chat is called something else now. A chat gets its name from the first thing that is said in it, so this usually comes once. It is only for agents of the person who runs the computer. For any other it is ignored.

```json
{ "type": "name", "start": "start_x7r2dv5mbq9tk3wz8nhc", "name": "Why does the queue fill up?" }
```

### `called`

The computer has another name in CloudReady now. It is only shown.

```json
{ "type": "called", "name": "Büro 💻" }
```

### `show`

Only a CloudReady before protocol 6 sends it. Opens a setting in Outpost, because the person who runs the computer pressed "Change" in CloudReady. It changes nothing: that is up to the person there.

```json
{ "type": "show", "what": "agent-limit" }
```

`agent-limit` is the only one that there is: how many agents can be on this computer at a time.

## From the computer

### `hello`

Opens a connection, and says all that CloudReady knows about the computer.

```json
{
  "type": "hello",
  "protocol": 7,
  "version": "0.6.0",
  "name": "office-desktop",
  "system": "linux",
  "products": [
    { "product": "prod_w5h9kx3nq7tb2mdz8vfr", "folder": "~/products/cloudready", "alone": true, "others": "yes" },
    { "product": "prod_k2m7tq9xw4hvb3n8rzcd", "folder": "~/dev", "alone": false, "others": "asked" },
    { "product": "prod_q8zt4nw6kx3hv9mb2rfc", "folder": "", "alone": false, "others": "no" }
  ],
  "permissions": {
    "newChat": "allow",
    "edit": "allow",
    "commands": "allow",
    "internet": "allow",
    "commit": "allow",
    "pullRequest": "allow",
    "pushMain": "never",
    "deploy": "ask"
  },
  "othersMay": { "pushMain": "runner", "deploy": "never" },
  "people": [
    {
      "id": "person_n4hq8zk2vw7xb5tm9rdc",
      "newChat": "ask",
      "edit": "allow",
      "commands": "allow",
      "commit": "allow",
      "pullRequest": "allow",
      "pushMain": "never",
      "deploy": "never"
    }
  ],
  "sandbox": "on",
  "agentLimit": 6,
  "websites": 42,
  "graphicsForAgents": false,
  "prompt": "This computer has an RTX 4090.\nUse it for training and for rendering videos.",
  "computer": {
    "system": "Ubuntu 24.04",
    "cpu": "Ryzen 9 7950X",
    "cores": 16,
    "memory": 67108864000,
    "storage": 1967317549056,
    "graphics": [{ "name": "NVIDIA RTX 4090", "memory": 25757220864 }],
    "docker": true,
    "browser": true
  },
  "agents": [
    { "start": "start_q4z8nw2kfy7cx5hb9mtj", "state": "running" },
    { "start": "start_k5bx8hw3zt6nq2mv9rdc", "state": "failed", "reason": "crashed" }
  ],
  "terminals": ["a5b8ad99093d6d25d05606a8cf13af974719bb6753971c2740836753eeed4a04"]
}
```

| Field | |
| --- | --- |
| `protocol` | See [versions](#versions) |
| `version` | Of Outpost. Line, 1 to 40 characters |
| `name` | Of the computer. Line, 1 to 200 characters |
| `system` | `linux`, `macos` or `windows` |
| `products` | At most 50: those that the person at this computer knows of. See below |
| `permissions` | What the person chose. All eight are always there |
| `othersMay` | What happens when an agent of someone else wants to push to main or merge (`pushMain`), or to deploy (`deploy`): `runner`, who runs the computer is asked, `person`, the person of the chat is asked, or `never`. It is what someone new has |
| `people` | At most 200: those who have permissions of their own on this computer. See below |
| `sandbox` | `on`, `off`, or `none` on a system that has none. With `off`, agents of the person who runs this computer work and push in all of that person's projects on it, and not only in the folder of the product. Agents of others don't run then |
| `agentLimit` | How many agents can be there at a time, 1 to 50 |
| `websites` | How many websites are on the list for "Only these websites", 0 to 100,000. Which those are isn't sent |
| `graphicsForAgents` | Whether agents here can use the graphics card |
| `prompt` | Only while Outpost still has a [starting prompt](#start) of its own from before protocol 6, and never empty. CloudReady takes it when it keeps none, and says with `promptKept` in [`connected`](#connected) that Outpost can delete it. With protocol 5 it is always there, as in [`prompt`](#prompt) |
| `computer` | What this computer has. See below |
| `agents` | At most 100: `start`, `state` and `reason` as in [`agent`](#agent). Those that are here, and those that ended without a message about it having arrived |
| `terminals` | As in [`terminals`](#terminals) |

| In `products` | |
| --- | --- |
| `product` | Its id |
| `folder` | Where its agents work. Line, 0 to 400 characters, with `~` for the home folder. Empty while none is chosen |
| `alone` | Whether no other product is in that folder, in a folder in it, or in one around it |
| `others` | What the person at this computer said to agents of others: `yes`, `no`, or `asked` while that question is open |

| In `people` | |
| --- | --- |
| `id` | Of the person, as in the `users` of [`products`](#products) |
| `newChat`, `edit`, `commands`, `commit`, `pullRequest` | As in `permissions`. The internet and the sandbox are the same for everyone, so they aren't here |
| `pushMain`, `deploy` | As in `othersMay` |

It is what counts for that person, so it is never more than what `permissions` allows. Everyone who isn't in the list has what is in `permissions` and `othersMay`.

| In `computer` | |
| --- | --- |
| `system` | Its name and version, such as "Ubuntu 24.04", "macOS 26.1" or "Windows 11". Line, 0 to 100 characters |
| `cpu` | The name of the processor, such as "Ryzen 9 7950X" or "Apple M4 Max". Line, 0 to 100 characters |
| `cores` | How many it has |
| `memory` | In bytes |
| `storage` | In bytes: the size of the disk that the folders of the products are on, or the home folder while there are none |
| `graphics` | At most 8 graphics cards: `name`, a line of 1 to 100 characters, and `memory`, in bytes |
| `docker` | Whether agents can use Docker |
| `browser` | Whether agents can show pages in a browser |

A text is empty and a number is 0 when Outpost can't find it out. **Nothing else about the computer is sent**: no serial number, no name of a user, no address in a network, and no list of programs.

**`never` in `permissions` counts for everyone:** `othersMay` can't give more. What is `allow` there is still asked about for agents of others when it is about pushing to main or deploying.

**All permissions count wherever an agent works.** With the sandbox off, the `folder` of an [`ask`](#ask) can be outside of the one of the product: it is the real one of the repository.

**The names of the folders and the permissions are sent so that CloudReady can show them**, such as "On office-desktop, in ~/products/cloudready". It can't change them. Nothing else about the files is in a message, apart from what an [`ask`](#ask) shows. What isn't sent: the lists of websites, what the browser that agents can open may reach, and which logins were opened for deploying. An [`ask`](#ask) only names of what kind those are, such as "AWS".

| Permission | Can be | About |
| --- | --- | --- |
| `newChat` | `allow`, `ask` | Start an agent for a new chat. `ask` comes up on the desktop |
| `edit` | `allow`, `ask`, `never` | Read and edit files in the folder. With `sandbox` `off`, also elsewhere |
| `commands` | `allow`, `ask`, `never` | Run commands |
| `internet` | `allow`, `listed`, `never` | Use the internet. `listed` is "Only these websites" |
| `commit` | `allow`, `ask`, `never` | Create branches and commits |
| `pullRequest` | `allow`, `ask`, `never` | Push branches and create pull requests |
| `pushMain` | `allow`, `ask`, `never` | Push to main or master, and merge |
| `deploy` | `allow`, `ask`, `never` | Deploy |

### `products`

The `products` of the [`hello`](#hello), when nothing else changed.

```json
{
  "type": "products",
  "products": [{ "product": "prod_w5h9kx3nq7tb2mdz8vfr", "folder": "~/products/cloudready", "alone": true, "others": "yes" }]
}
```

### `prompt`

Only with a CloudReady before protocol 6, which keeps no [starting prompt](#start) itself: Outpost uses the one in its settings, from before it was changed in CloudReady. It is in the [`hello`](#hello), and this comes when somebody changed it in the file.

```json
{ "type": "prompt", "prompt": "This computer has an RTX 4090.\nUse it for training and for rendering videos." }
```

| Field | |
| --- | --- |
| `prompt` | All of the text, as in a [`start`](#start). Empty when there is none. Outpost takes blank lines at both ends away |

CloudReady shows it to those who can use the computer.

### `usage`

How busy the computer is.

```json
{ "type": "usage", "cpu": 37, "memory": 25769803776, "storage": 801234567168 }
```

| Field | |
| --- | --- |
| `cpu` | Percent of all cores together, a whole number from 0 to 100: the mean of the last minute |
| `memory` | In use, in bytes. What the system only keeps until a program needs the room isn't counted |
| `storage` | In use, in bytes, on the disk that `storage` in the [`hello`](#hello) is about |

It comes a few seconds after each [`connected`](#connected), and then at most once a minute, when one of the three is 5 points or more away from what was sent last. Points are percent of all that there is. It isn't sent while something of it can't be measured. CloudReady only knows it for as long as the connection is there.

### `update`

Whether there is a newer version of Outpost for this computer, and why it isn't installed.

```json
{ "type": "update", "state": "waiting", "latest": "0.7.0", "since": "2027-01-04T09:30:00Z" }
```

| Field | |
| --- | --- |
| `state` | One of those below |
| `latest` | The newer version, such as "0.7.0". Empty when there is none |
| `since` | When it became available to this computer: the time in UTC at which Outpost first saw a release that is newer than its own and that had been out for a day. A release after that doesn't change it. Empty when there is none |

| `state` | |
| --- | --- |
| `current` | There is no newer version, as far as Outpost knows |
| `soon` | It is about to be fetched or installed |
| `waiting` | It was fetched and checked, and agents have been working since. Outpost installs it when none of them does |
| `off` | The person doesn't want Outpost to update itself, or didn't say so yet |
| `cannot` | Outpost can't replace its own program there. `latest` and `since` can be empty |
| `failed` | It couldn't be fetched, a check failed, or it didn't start there. Outpost says why in its own window |

It comes after each [`connected`](#connected), each time that it changes, and once a day while there is a newer version. CloudReady shows it to who runs the computer. When it is `waiting` for 7 days, CloudReady sends them an email, once for each version. **There is no message that starts an update**, or that says what a newer version is: Outpost looks at GitHub for that.

### `leave`

The person at this computer said "Don't connect" to this product, or disconnected it in Outpost. It isn't connected to it any more then. Its agents here stop, and no other one starts.

```json
{ "type": "leave", "product": "prod_k2m7tq9xw4hvb3n8rzcd" }
```

Outpost says it again after a new connection, for as long as the product is still in the [`products`](#products) of CloudReady.

### `agent`

How the agent of a start is doing, each time that this changes.

```json
{ "type": "agent", "start": "start_x7r2dv5mbq9tk3wz8nhc", "state": "waiting" }
```

```json
{ "type": "agent", "start": "start_q4z8nw2kfy7cx5hb9mtj", "state": "failed", "reason": "not-logged-in" }
```

| `state` | |
| --- | --- |
| `waiting` | For the person to approve the chat on the desktop |
| `starting` | It was approved, or needs no approval |
| `running` | The agent runs. Whether it is in its chat, CloudReady sees by itself |
| `declined` | "Not now" on the desktop |
| `stopped` | By a `stop`, by the person in Outpost, or by something that they changed there |
| `cut-off` | It was here when Outpost ended or crashed, and nobody had stopped it. In a version before 5 this is `stopped` too |
| `failed` | It couldn't start, or it broke. Always has a `reason`, which no other state has |

Nothing comes after `declined`, `stopped`, `cut-off` and `failed`. "Try again" is a new `start` with an id of its own.

**An agent that was cut off comes back.** After the next `hello`, CloudReady sends a new `start` for its chat, as for one that it thought was there and that isn't in the `hello`. It sends them one after the other, the oldest first: the next one when the one before is `running`, waits for the person, or didn't start. It doesn't for one that the person stopped, wherever that was, one that `failed`, and one that was cut off again and again within minutes. The new agent is another one: it hears from CloudReady what was said in the chat, and that the one before was cut off.

| `reason` | |
| --- | --- |
| `no-folder` | No folder is chosen for this product on this computer |
| `folder-gone` | One is chosen, but it isn't there any more |
| `not-installed` | Claude Code isn't on this computer |
| `outdated` | Claude Code is too old |
| `not-logged-in` | Claude Code isn't logged in |
| `no-sandbox` | The sandbox is on and doesn't work |
| `too-many` | As many agents run as the person allows here |
| `not-shared` | It is for someone else, and [something that this needs](#protocol) isn't true here. The log on the computer says what |
| `crashed` | It ended by itself, also after it was started again |
| `other` | The log on the computer says more. That isn't sent, because it can have anything in it |

### `ask`

An agent wants to do something that is set to Ask.

```json
{
  "type": "ask",
  "request": "request_t6mw3zq8xb5kv9hn2rdf",
  "start": "start_q4z8nw2kfy7cx5hb9mtj",
  "permission": "deploy",
  "exact": "npm run build &&\n  npm run deploy -- --name \"Größe\"",
  "folder": "~/dev/cloudready",
  "to": "person",
  "logins": ["AWS"],
  "why": [
    { "permission": "deploy", "found": ["npm run deploy"] }
  ]
}
```

| Field | |
| --- | --- |
| `request` | Id, which Outpost makes |
| `start` | Which agent |
| `permission` | The one behind it: `edit`, `commands`, `commit`, `pullRequest`, `pushMain`, `deploy` or `browser-internet` |
| `exact` | The exact command, the file for `edit`, or the name of the website for `browser-internet`. 1 to 16,000 characters, of any kind and with line breaks |
| `folder` | Where it runs. Line, 1 to 400 characters |
| `to` | Who answers it: `person`, the one of the chat, or `runner`, who runs the computer |
| `logins` | Of what the command could read the login on this computer. At most 10 names, such as "AWS", never a path. Mostly empty. When it isn't empty, the question has to say so, and that all code of the project which the command runs can read them until it ends |
| `why` | Why it is asked: at most 6 entries, one for each permission that is set to Ask and that this needs, the one that matters most first. Can be empty. See below |

**`why` says which rule asks, and what in the command set it off**, so that whoever answers knows what it is about:

| Field | |
| --- | --- |
| `permission` | As the field `permission`. No permission is there twice |
| `found` | At most 3 parts of the command that set it off, such as "npm publish" or "./deploy-prod.sh", each 1 to 100 characters. Empty when it is the whole command or a file, or when it can't be said |

Each part is a piece of `exact`, literally. A message with another one is refused, so nothing can be shown that isn't in the shown command. It changes nothing about what is asked or allowed. With a login, the list can be empty, because it is asked whatever the permissions say.

**A command that asks for a login by its name is always a `deploy` with `logins`**, whatever it does and however the permission `deploy` is set, and each time that it runs. For an agent of someone else, `to` is always `runner` then. With the setting "Never" for logins by an answer in a chat, `logins` is empty, and an [`answer`](#answer) opens none. A CloudReady before version 5 can't show this, so it isn't asked.

**What an agent of someone else wants to push to main, merge or deploy, is up to who runs the computer** when `othersMay`, or what `people` has for that person, says `runner`, because it uses their logins. They see the exact command, the folder and whose agent it is, on the computer or in CloudReady, and nothing of the chat. The person of the chat can't answer it:

```json
{
  "type": "ask",
  "request": "request_v3kz8nt5wq2xb7hm4rdc",
  "start": "start_b2wd9hk4xz7qm5tv8nrc",
  "permission": "pushMain",
  "exact": "git push origin main",
  "folder": "~/products/cloudready",
  "to": "runner",
  "logins": [],
  "why": [
    { "permission": "pushMain", "found": [] }
  ]
}
```

An agent has at most 20 of these open. Outpost keeps what is more until one of them is answered or withdrawn.

- **`exact` is what will run, never what the agent says about it.** Agents write a description next to a command, and that isn't sent.
- **`browser-internet` isn't in the `hello`.** It is about the browser window that an agent can open, and not about the agent's own internet. The setting stays on the computer, and only its questions come here. A website that was allowed counts until the window closes.
- **It is never cut.** Outpost refuses a longer command without asking, and tells the agent why.
- Whoever shows it shows all of it, and makes characters visible that can't be seen.
- CloudReady passes it on to the page of that chat, and doesn't keep it. It only remembers the id and the answer, until the agent has ended.
- After a new connection, Outpost sends each request that is still open again, with the same id. If CloudReady has an answer already, it sends that again.

### `answered`

Who runs the computer answered an [`ask`](#ask) in Outpost itself. Outpost has done with it already what they said, so CloudReady only takes the question away.

```json
{ "type": "answered", "request": "request_v3kz8nt5wq2xb7hm4rdc", "allow": true }
```

The first answer counts, wherever it is given. When an [`answer`](#answer) comes after that, Outpost says this again.

### `needs`

An agent can't continue by itself, and why.

```json
{ "type": "needs", "request": "request_r5tz8mk2wq7xb4nc9hvd", "start": "start_q4z8nw2kfy7cx5hb9mtj", "kind": "safeguard" }
```

```json
{
  "type": "needs",
  "request": "request_c3hx7vn9kt2mw5zq8bdr",
  "start": "start_q4z8nw2kfy7cx5hb9mtj",
  "kind": "usage-limit",
  "resets": "2026-12-23T18:00:00Z"
}
```

| Field | |
| --- | --- |
| `request` | Id, which Outpost makes |
| `start` | Which agent |
| `kind` | One of those below |
| `resets` | When the limit is over: a time in UTC, with seconds. Only for `usage-limit`, and only when Claude Code says it |

| `kind` | | It is withdrawn when |
| --- | --- | --- |
| `safeguard` | Claude's safeguards flagged a message, and Claude Code asks whether another model should do it. The answer is a [`choose`](#choose) | Claude Code takes the question back |
| `usage-limit` | The account can't use Claude Code for now | The agent is back at work |
| `turn-failed` | A turn ended with an error, so the last message may not be done. Also after a flagged message that Claude Code has no other model for | The agent hears a new message, or says something in the chat |
| `unknown` | It waits for something that Outpost doesn't know | The agent continues |

- **What Claude Code says about it isn't sent**, because that can have anything in it. It is in the log on the computer.
- All of them are also withdrawn when the agent ends.
- An agent has at most 20 `ask` and `needs` open, both together.
- After a new connection, Outpost sends each one that is still open again, with the same id. If CloudReady has a choice already, it sends that again.

### `withdraw`

Nobody has to answer that `ask` or `needs` any more, such as when the turn of the agent was interrupted or it was stopped.

```json
{ "type": "withdraw", "request": "request_t6mw3zq8xb5kv9hn2rdf" }
```

An `answer` or a `choose` that was on its way counts for nothing.

### `new-key`

Asks for a [`key`](#key), because a key connects an agent only once.

```json
{ "type": "new-key", "start": "start_q4z8nw2kfy7cx5hb9mtj" }
```

It is for an agent that lost its chat while CloudReady was away, one that is started again after a crash, one that is started again because the person changed the settings of Outpost, and one that was approved after its key was over. All but the last continue in the same session, and the agent stays `running` to CloudReady. CloudReady only answers it for a start of this computer that hasn't ended. If it has, CloudReady sends `stop`.

### `wake`

Something that the agent of this start left in the background is over, and the agent waits in its chat. Claude Code only says how that ended when the `listen` of the agent returns, so CloudReady has it return.

```json
{ "type": "wake", "start": "start_q4z8nw2kfy7cx5hb9mtj" }
```

What it was, and how it ended, isn't in it.

### `terminals`

The agents that run in terminals on this computer, without Outpost. It is always the whole list, each time that it changes. CloudReady offers the person to move the chats of those to Outpost.

```json
{ "type": "terminals", "terminals": ["a5b8ad99093d6d25d05606a8cf13af974719bb6753971c2740836753eeed4a04"] }
```

Each is the SHA-256 of the key in the address that the agent is connected to, `/mcp/<key>`, in hex. At most 100.

- **How the computer finds them:** every 10 seconds, while it is connected, it looks through the processes of this user. It reads the command line of those that are Claude Code or Node.js, which older versions of Claude Code run in, and looks for the address of its own CloudReady in `--mcp-config`. Nothing else of a command line is used, and none is stored, logged or sent.
- **Only the hash is sent.** It opens nothing, and the key can't be found from it. CloudReady knows which connection has that hash, and ignores those that aren't in a chat of the same person.
- **Which are in the list:** all of those, also the ones that work outside of the folders of the products. While no product has a folder, the list is empty.
- **Not in the list:** agents of Outpost itself, and those that were connected in another way than with the command from CloudReady.

### `migrate`

The person pressed "Migrate terminal agents" in Outpost, for one of the agents in [`terminals`](#terminals).

```json
{ "type": "migrate", "terminal": "a5b8ad99093d6d25d05606a8cf13af974719bb6753971c2740836753eeed4a04" }
```

It is the same as "Migrate" in the chat of that agent: CloudReady waits until the agent has finished its task, has it write a handover, and sends a [`start`](#start) with `takes`. Nothing is started or ended before that. CloudReady ignores it when that agent isn't in a chat of the person who runs this computer. Sent again while that agent is on its way, it changes nothing.

### `blocked`

The agents in terminals that wait for something which can only be answered there. It is always the whole list, each time that it changes, and once on each new connection.

```json
{
  "type": "blocked",
  "terminals": [
    { "terminal": "a5b8ad99093d6d25d05606a8cf13af974719bb6753971c2740836753eeed4a04", "waits": "permission" },
    { "terminal": "5feceb66ffc86f38d952786c6d696c79c2dbc239dd4e91b46729d73a27fb57e9", "waits": "input" },
    { "terminal": "6b86b273ff34fce19d6b804eff5a3f5747ada4eaa22f1d49c01e52ddb7875b4b", "waits": "dialog" },
    { "terminal": "d4735e3a265e16eee03f59718b9b5d03019c07d8b6c51f90da3a666eec13ab35", "waits": "other" }
  ]
}
```

`terminal` is the hash as in [`terminals`](#terminals). At most 100.

| `waits` | For |
| --- | --- |
| `permission` | Being allowed something |
| `input` | An answer to a question of the agent |
| `dialog` | An answer to a dialog of Claude Code itself |
| `other` | Something else |

- **It can have agents that aren't in `terminals`**, such as while no folder is chosen. Those are only reported. A `start` can't take over from them.
- **What is asked isn't sent.** Outpost doesn't know it either: it asks Claude Code with `claude agents --json`, and that only says what kind of thing a session waits for.
- **Not recognised:** the question whether a folder is trusted, and the login when Claude Code starts for the first time. Claude Code has no session yet that it could list.

### `ended`

What became of an [`end`](#end).

```json
{ "type": "ended", "start": "start_n6tk3hx9vq2wz8bm4rdf", "how": "ended" }
```

| `how` | |
| --- | --- |
| `ended` | The program ended |
| `gone` | It had ended before |
| `failed` | It is still there, or Outpost didn't end it, because one of the checks failed. The person can close it |

### `alive`

The [sign of life](#signs-of-life).

```json
{ "type": "alive" }
```

## Losing the connection

**The agents continue.** They have a connection of their own.

Outpost tries again after about 1, 2, 4, 8, 16 and 32 seconds, and then once a minute. Each pause is between half and one and a half times as long. After sleep, or when the network is back, it tries at once. The pauses only start from the beginning once a connection was there for a minute. Otherwise two programs with the same credential would take it from each other every second.

**Nothing that was on its way is needed.** After each `hello`, both sides say again what counts:

| What could have got lost | How it comes back |
| --- | --- |
| How an agent is doing | It is in `agents` of the `hello` |
| That an agent ended | In `agents` too, until a message about it or a `hello` with it has arrived |
| `start` | CloudReady sends it again, until it hears an `agent` about it |
| `stop` | CloudReady sends it again when an agent is in the `hello` that should have stopped |
| `ask`, `needs`, `new-key` | The computer sends those that are open again |
| `end` | CloudReady sends it again until it hears an `ended`. One that was done already gets the same `ended` again |
| `terminals`, `prompt`, `products` of the computer | They are in the `hello` |
| `usage`, `update` | The computer sends it again after each `connected` |
| `products` of CloudReady, `called` | They come after each `connected`, which has the name |
| `show` | It doesn't. The person can press it again |
| `migrate` | It doesn't. The person can press it again |
| `leave` | The computer sends it again when the product is still in the `products` of CloudReady |
| `answered` | The computer sends it again when an `answer` comes. An `ask` that isn't sent again after a `hello` is over |
| `blocked` | The computer sends it again after each `connected` |
| `answer`, `choose`, `key` | They come again after the `ask`, the `needs` or the `new-key` |
| `interrupt` | It doesn't. The agent hears of the message the next time that it uses its chat |
| `notify` | CloudReady sends it again after a `hello`, and when the agent uses its chat, for as long as a message waits |
| `wake` | The computer sends it again when the agent still waits |
| `withdraw` | A request that isn't sent again after a `hello` is over |
| `name` | CloudReady sends the names of the agents in the `hello` |

An agent that CloudReady thought was there, and that isn't in the `hello`, isn't on the computer any more. It was [cut off](#agent), so another one starts in its place.

## Versions

`protocol` is one number for all of this, now 7. It isn't the version of Outpost.

| `protocol` | |
| --- | --- |
| 7 | New: `update`. All else is as in 6 |
| 6 | What the computer has, how busy it is, permissions for each person, and a starting prompt that CloudReady keeps. New: `usage`; `computer`, `websites`, `graphicsForAgents` and `people` in `hello`, where `prompt` is only there while Outpost still has one of its own; `prompt` in `start`; `promptKept` in `connected`; `work` and `users` in `products` of CloudReady. There is no `show` and no `prompt` any more |
| 5 | A folder for each product, and agents of others. New: `products` of both sides, `called`, `show`, `answered`, `prompt`, `leave` and `migrate`; `name` and `runner` in `connected`; `by` and `own` in `start`; `products`, `othersMay`, `agentLimit` and `prompt` in `hello`, which has no `folder` any more; `to`, `logins` and `why` in `ask`; the state `cut-off` and the reason `not-shared`; `product` in the answer about a setup key. A message from CloudReady can have 64 KB and not 16 |
| 4 | New: `interrupt`, `notify` and `wake` |
| 3 | New: `needs`, `blocked` and `choose` |
| 2 | One folder for all products, `terminals`, `takes`, `end` and `ended` |

- **Every change is a new number**, also a new field or a new reason, because both sides refuse what they don't know.
- **Outpost speaks 7, 6, 5, 4, 3 and 2.** It says `hello` with 7 first, on each connection. With 6 it says nothing about a newer version. With 5 it also says nothing about what the computer has and how busy it is, and the starting prompt is the one in its settings, which it tells in the `hello` and with `prompt`. With 4 there are no agents of others, and a `folder` in the `hello` in place of what is new there: the one that all products share, or the first one of a product. With 3 there also is no `interrupt` and no `notify`, so an agent only hears of a message to read now the next time that it uses its chat, and of any other when it listens. There is no `wake` either: CloudReady tells such an agent to wait for its commands before it listens. With 2 it sends no `needs` and no `blocked`, and ignores a `choose`: everything else works as before. A message that Claude's safeguards flagged isn't done then, and no other model gets it.
- **CloudReady speaks several at once**, and to each computer only the one that its `hello` has. Someone who doesn't update keeps what they have.
- **CloudReady reads `type` and `protocol` first**, before it checks the rest. Those two stay as they are in every version.
- When it doesn't speak that one, it answers with 409 and those that it does: `{ "speaks": [1, 2, 3, 4, 5] }`. Outpost then:
  - connects with the highest that it speaks as well, or
  - when all of them are newer than its own, says that there is a new version, and doesn't try again until it was updated, or
  - when all of them are older, tries again once a minute: CloudReady is about to be updated.

## Setting up

These are plain requests with one answer, for `outpost install`, `login`, `logout` and `uninstall`. They are read as strictly as the messages. A failed one has a status and a sentence for the log. Only the status counts.

### `POST /api/outpost/setup/look`

Whose setup key is this? The person sees that on the desktop and has to agree before the computer connects.

```json
{ "key": "7f3ab81c04d94e65a2c7f90b13e8d652", "protocol": 7 }
```

```json
{
  "account": "sam@example.com",
  "product": { "id": "prod_w5h9kx3nq7tb2mdz8vfr", "name": "CloudReady", "others": "everyone", "people": 4 }
}
```

`product` is the one that the computer gets connected to, with `id`, `name`, `others` and `people` as in [`products`](#products). It is missing when the key isn't for one, and before protocol 5.

`protocol` is the one that Outpost asks with. 409 says that CloudReady doesn't speak it, as for a [`hello`](#versions), and then Outpost asks again with the one before it, down to 2. The request doesn't use the key up. 404 says that the key is unknown, used or over: they aren't told apart.

### `POST /api/outpost/setup`

Uses the key up, and connects this computer to the account.

```json
{
  "key": "7f3ab81c04d94e65a2c7f90b13e8d652",
  "credential": "gc_EXAMPLE-not-a-real-credential_0123456789abc",
  "name": "office-desktop",
  "system": "linux"
}
```

```json
{ "computer": "computer_z3qk8wn5xt7bm2hv9rdc" }
```

- **The computer makes its credential by itself**: `gc_` and 32 random bytes as base64url. CloudReady only keeps a hash of it.
- So when the answer got lost, the computer sends the same again and gets the same answer, for as long as the key lasts. With another credential, a used key gets 404.
- The credential only opens the addresses in this document. It can't open the account.

### `DELETE /api/outpost/computer`

With the credential. Logs this computer out: the credential ends. 204, and 401 when it had ended before.

## Logging in again

A computer that was logged out keeps its permissions, and remembers which product was in which folder. "Log in" brings it back without a new setup: a person says yes in the browser, where they are logged in to CloudReady. To CloudReady it is a new computer then, connected to no product. Each one that is connected again is asked about at the computer again, with the folder that it had before as the suggestion. Outpost never asks for a password or a code from an email.

### `POST /api/outpost/login`

Without a credential that counts already. Asks for this computer to be logged in.

```json
{
  "credential": "gc_EXAMPLE-not-a-real-credential_0123456789abc",
  "name": "office-desktop",
  "system": "linux"
}
```

```json
{ "login": "login_p6xk2wq9tz4hm8vb3ndc", "code": "KDRT-4821", "lasts": 600000 }
```

- **The computer makes a new credential by itself**, as in the setup. It opens nothing until the person said yes, and it is the secret that only this computer has. It is never in the address, in the code or in an answer.
- `login` goes into the address that Outpost opens: `/app/login/<login>`, at the CloudReady of the settings. The page shows the code, the name of the computer, and "Log in" and "Cancel". It asks for a login first where there is none.
- `code` is only there to compare: Outpost and the page both show it. It opens nothing. 4 capital letters, a dash and 4 digits.
- It works once. CloudReady tells the account by email, as with a new computer.

### `GET /api/outpost/login`

With the new credential, every 2 seconds. 204 until the person said yes, and then:

```json
{ "account": "sam@example.com", "computer": "computer_z3qk8wn5xt7bm2hv9rdc" }
```

From then on the credential counts. 404 says that the person said no, or that the time is over. With any other answer, or none, the computer continues to ask until `lasts` is over.

The folders and the permissions belong to the computer, so they stay, also when `account` is another one than before. What was agreed to about agents of others ends then.

### `DELETE /api/outpost/login`

With the new credential. The person cancelled on the computer. 204, and 404 when it was over. If someone said yes in the same moment, the computer is disconnected again.

## Opening a chat

Pressing a chat in Outpost opens this address in the browser, at the CloudReady of the settings:

```
/app/chats/<chat>
```

`<chat>` is the id from the [`start`](#start). There is no key in it: the page asks for a login where there is none, and only shows a chat to its owner.

## In the code

| | Outpost | CloudReady |
| --- | --- | --- |
| Types, and what is refused | `internal/protocol` | `packages/shared/src/outpost.ts` |
| Examples | `internal/protocol/examples` | `packages/shared/examples/outpost` |
| The test that reads them | `internal/protocol/protocol_test.go` | `packages/api/test/outpost.test.ts` |

The examples are the same files in both. `from-server-5.json` has what CloudReady only says in version 5, and `refused.json` has messages that each side has to refuse. A change of a message goes in this document, in both codes and in both sets of examples. This shows whether they are still the same:

```sh
diff -r internal/protocol/examples <cloudready>/packages/shared/examples/outpost
```
