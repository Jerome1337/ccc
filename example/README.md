# Example config

A small config repo for ccc, laid out the way ccc expects. Copy it to start your own.

## Try it

Run it in an empty folder, so nothing of yours changes:

```bash
mkdir /tmp/try-ccc && cd /tmp/try-ccc
ccc init --from Jerome1337/ccc/example
```

ccc copies the `project/` folder into the current folder and records the source in `.claude/ccc-lock.json`, so `ccc update` fetches it again later.

## What's inside

```
ccc.yml                        turns on Cursor output. ccc does not copy this file
global/                        → ~/.claude
├── CLAUDE.md                  rules for every project
├── ccc.yml                    MCP servers and plugins
├── agents/code-reviewer.md    a subagent that reviews the diff for bugs
└── skills/commit/SKILL.md     /commit, with a Conventional Commits message
project/                       → the project root
├── CLAUDE.md                  rules for this project
└── .claude/
    ├── rules/testing.md       when to write and run tests
    └── settings.json          allows the lint and test scripts, blocks .env files, sandboxes Bash
```

`ccc update --global` installs `global/` into `~/.claude` and adds the servers and plugins from `global/ccc.yml` with the `claude` CLI. `ccc init` installs `project/` into the current project. The root `ccc.yml` also writes Cursor files. `ccc init` writes `AGENTS.md` from `CLAUDE.md` and `.cursor/rules/testing.mdc` from the testing rule. `ccc update --global` writes `~/.cursor/rules/CLAUDE.mdc` from the global `CLAUDE.md`. Delete the root `ccc.yml`, or set `cursor: false`, to install the Claude files only.

## Make it yours

Copy `global/` and `project/` into a new repo, edit the files and push it. Then install it on each machine and in each project:

```bash
ccc update --global --from you/claude-config
ccc init --from you/claude-config
```

To start from the config already on your machine instead, use `ccc export`, as the [README](../README.md#start-from-the-setup-you-have) explains.
