# kalango

The app that shows what's installed on a kalango machine and helps keep it updated:
openSUSE Tumbleweed with KDE Plasma, the kalango way.

```
kalango                       open the app
kalango inventory [--json]    print what's installed
kalango dup --dry-run --json  print what an update would change (asks for the root password)
kalango mcp                   let AI agents see and drive the open app (MCP over stdio)
kalango --ask-ai              open the app for an AI agent: first asks you what it may do
kalango --version
```

## Using it with AI

kalango can be driven by an AI agent while you watch every step on your screen. It's
for anyone who'd rather ask an assistant than learn zypper, and a safety net when an
update breaks something: the agent sees exactly what kalango shows.

**You stay in charge:**

- **You choose what the AI may do**, with `m` in kalango: **off** (the default, every
  time kalango opens), **watching** (it may read what's on screen) or **driving** (it may
  also open sections, select packages and run actions)
- **The AI never handles your password.** Anything that needs root stops at kalango's
  password screen, for you. The agent can't type into it, close it or read it
- **You see what it does**: the header shows each AI action for a few seconds, and
  History lists everything the AI did (also kept in `~/.local/state/kalango/ai.log`)
- **It only works locally**: kalango listens on `$XDG_RUNTIME_DIR/kalango.sock`, which
  only your user can open. That works from a text console too, when the desktop is down

**Set it up once**, for example in Claude Code:

```
claude mcp add kalango -- kalango mcp
```

Any MCP client works the same way: the command is `kalango mcp`, over stdio. Then open
`kalango` in a terminal, press `m` until it says **driving**, and ask your agent.

**Working through something together:** ask your agent to open kalango, for example "let's
run the update in kalango". It opens kalango on your screen, which first asks you what the
AI may do, and the conversation continues in kalango's chat (`t` to reply, `/done` to end
it and go back to your agent). kalango isn't an AI itself: it shows the messages of
whichever agent is connected and passes your replies back. While the AI drives, kalango
shows a gold strip and gold borders; `m` takes back control at any time.

## Development

```
make help
```
