<p align="center"><img src="assets/branding/agent-huddle-512.png" alt="" width="96" height="96"></p>

<h1 align="center">Agent Huddle</h1>

<p align="center">
A local console to watch your AI coding agents (<b>Claude Code</b> and, experimentally, <b>Codex</b>, <b>Gemini CLI</b> and <b>Copilot CLI</b>) in real time, <b>without spending a single extra token</b>.
</p>

<p align="center">
<a href="https://github.com/Faree2002/agent-huddle/actions/workflows/ci.yml"><img src="https://github.com/Faree2002/agent-huddle/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
<a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="MIT license"></a>
<img src="https://img.shields.io/badge/Go-1.26-00ADD8.svg" alt="Go 1.26">
<img src="https://img.shields.io/badge/Windows%20%C2%B7%20Linux%20%C2%B7%20macOS-lightgrey.svg" alt="Windows, Linux, macOS">
</p>

<p align="center"><a href="README.md">Español</a></p>

![Agent Huddle: one sentence on top says how many sessions need you; below, one card per session explains what it is doing, with a "Go to session" button](docs/media/consola.png)

<sub>Screenshots use demo data sent through the real hook. The screenshots show the Spanish interface; it is also available in English and follows the browser or Windows language.</sub>

With several Claude Code sessions open (subagents, worktrees, background tasks) it is easy to miss that one has been waiting for permission for ten minutes, or that another keeps re-running the same failing test. Agent Huddle puts all of it in one place, on your PC or your phone.

It uses no AI model to supervise: it listens to the [hooks](https://code.claude.com/docs/en/hooks) Claude Code already runs, applies local rules and serves the state at `http://127.0.0.1:7357`. One Go executable, no cloud services, no C toolchain.

> **Status: observation (v0.4).** Huddle shows what your agents are doing; it does not approve permissions, pause or cancel. Control features stay disabled until they pass their own audit.

## Features

- **Needs your attention** at the top: pending permissions and questions, tools failing in a loop, API errors and **lost processes** (Claude exited without notice). The tab icon turns orange when something is waiting.
- **Live agents**: main session, subagents and teammates, with the current tool and how long it has run, grouped by Git repository (worktrees together).
- **Confirmed vs. inferred**: every fact says where it comes from. A parent → subagent link stays *inferred* until Claude Code confirms it.
- **On-demand detail** per agent, Huddle-only aliases and roles (they never touch Claude), error history and live activity.
- **Windows notifications**: when an agent waits for your permission or answer and you are not looking at Agent Huddle, you get a notification; click it to open that session. It never shows the command, and you can turn it off in Settings → Notifications.
- **Phone view on your LAN** (`serve --lan`): scan a one-time QR code from the PC to open it, or use the access code. Separate screens for Home, Sessions, Activity and Settings.
- **No lost events**: if Huddle is closed, the hook spools events and they are loaded later, marked as *deferred*.
- **Maintenance without a terminal**: in Settings you can back up the history, go back to a copy and check the installation. Before repairing anything it shows what will change and asks you to confirm.
- **Multi-provider ready**: the core works on canonical events and each AI plugs in through an adapter with a conformance test kit. It reads Claude Code and, experimentally, Codex, Gemini CLI and GitHub Copilot CLI. Connect each one with a button in Settings → Providers (or with `huddle install-hooks --provider codex`, `gemini-cli` or `copilot-cli`), no account needed; Codex also asks you to approve it: in its app, under Settings → Hooks; in the terminal, with `/hooks`. Gemini and Copilot wait for each hook, so every step may take a few tenths of a second longer.
- **Usage limits**: shows what each tool reports, with no estimates. Codex is checked with a button (or `huddle limits codex`); the Claude Code percentage (Pro, Max and Ultra plans) is turned on with `huddle limits claude on`, which uses its status line only if you do not have your own.
- **Task sharing (optional, experimental, Windows)**: you write a task for Codex or Gemini, or Claude proposes it from its own sessions, and you approve each one in a Windows dialog. Agent Huddle does not start Claude. Codex does each task in a separate copy of the project (or Gemini, if you turn it on: Agent Huddle downloads Google's official program and you only sign in). You choose which one does code, text and images (images: Codex or, with your own Google key, Nano Banana, which charges about US$0.04 each), and you see the answer and the changes on the **Tasks** screen. It never applies or pushes them. Off by default: turn it on in Settings → Task sharing.

## Install (Windows)

1. Download `AgentHuddle-<version>-windows-amd64.zip` from [Releases](https://github.com/Faree2002/agent-huddle/releases) and unzip it.
2. Double-click **`huddle.exe`** (or run `huddle.exe setup`).

Setup copies the program to `%LOCALAPPDATA%\Programs\AgentHuddle\`, **shows the changes to `~/.claude/settings.json` and asks before applying them** (with a backup, keeping any other hooks), and creates an **Agent Huddle** shortcut. Hooks use `huddlew.exe`, a console-less build, so no windows flash on each event. `huddle.exe uninstall` removes only Huddle's hooks and shortcuts.

**Mac (experimental, macOS 12 or later):** download the file that ends in `-macos.zip` from [Releases](https://github.com/Faree2002/agent-huddle/releases) (for Apple Silicon and Intel), unpack it and open **Instalar Agent Huddle**. It is not signed with an Apple account: macOS blocks it the first time and you have to allow it in *System Settings → Privacy & Security → Open Anyway*. It creates **Agent Huddle** in your user's Applications folder; the interface opens in the browser, and *Quit* in the Dock closes it. There is no tray icon, and new versions are installed by hand.

Setup does not add `huddle` to the PATH: Agent Huddle shows its commands with the full path, ready to copy.

From source (Go 1.26+): `go build -trimpath -o huddle ./cmd/huddle && ./huddle setup`.

## Privacy

- Stores **metadata only** in a local SQLite database (tool, file, trimmed and redacted command, result, duration). File contents and tool outputs are dropped by the hook before they are sent.
- Secrets are redacted by pattern (best effort). Data is kept for 30 days by default. Nothing leaves your machine.
- Ingest accepts loopback connections only, with a token, a `Host` check and a strict CSP.

## How it works

```
Claude Code ──async hook (exec, no shell)──► huddle hook ──► 127.0.0.1:7357 ──► SQLite + rules ──► UI (SSE)
                                                 └── Huddle closed ──► spool ──┘
```

Hooks are asynchronous, print nothing and always exit 0, so Claude's behavior is unchanged. No `prompt` or `agent` hooks are used. The only exception to "no extra tokens" is task sharing, which is off by default: each task you approve uses the account of the AI that does it and, if Claude proposed it, its session too.

## Independent project

Agent Huddle is an independent project: it is not made or endorsed by Anthropic, OpenAI, Google or GitHub. Each AI works through its official program, with your own account. The usage is yours and follows your terms with each company. Claude and Claude Code are trademarks of Anthropic; the other names are trademarks of their owners.

## License

[MIT](LICENSE) © 2026 Fabricio Pereira.
