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

![Agent Huddle: the sessions sit around a table; the one that needs you raises a hand, and beside it is the notice with a "Go to session" button](docs/media/consola.png)

<sub>Screenshots use demo data sent through the real hook. The screenshots show the Spanish interface; it is also available in English and follows the browser or Windows language.</sub>

With several Claude Code sessions open (subagents, worktrees, background tasks) it is easy to miss that one has been waiting for permission for ten minutes, or that another keeps re-running the same failing test. Agent Huddle puts all of it on one screen, on your PC or your phone.

It uses no AI model to supervise: it listens to the [hooks](https://code.claude.com/docs/en/hooks) Claude Code already runs, applies local rules and shows the state in its own desktop window (and on your phone, if you want). It is a single Go executable, with no cloud services and no C dependencies.

> **Status: observation.** Huddle shows what your sessions are doing, but it does not approve their permissions, pause them or cancel them: those functions stay disabled until they pass their own audit.
>
> **Versions:** the latest release is **1.0.0**. Anything marked **[1.1]** is part of 1.1.0, which is in preparation and cannot be downloaded from Releases yet.

## What it does

- **[1.1] Home is a round table**: each open session is a character in the color of its AI, and those that need you raise a hand. With more than six, the ones that do not need you are grouped. In 1.0.0, Home is one sentence and a card per session.
- **Needs you**: pending permissions and questions, tools failing in a loop, API errors and sessions that **closed without notice**, each explained in words ("Asks permission to run a command") and with a **Go to session** button, which brings the terminal or VS Code where it runs to the front (on Windows and Mac; on Mac it brings up the app, not the exact tab). **[1.1]** If the session runs in the Claude app, that same session opens.
- **What each session is doing**: what it is doing now ("Running a command: npm test"), its helpers (subagents and teammates) and how long it has been running. **[1.1]** The list is grouped by what each one needs and, on wide screens, the details sit beside it; the sidebar shows the projects and the reported usage limits.
- **Confirmed vs. inferred**: every fact says where it comes from. A parent → subagent link, for example, is marked *inferred* until Claude Code confirms it.
- **Details of each session**: who works in it, the history of each agent, Huddle-only aliases and roles (they never touch Claude) and the technical data. **Activity** shows what is happening live and the errors.
- **Windows notifications**: when an agent waits for your permission or answer and you are not looking at Agent Huddle, you get a notification; click it to open that session. It never shows the command, and you can turn it off in Settings → Notifications.
- **Phone on your local network** (`--lan`): scan a QR code from the PC to get straight in, or use the access code.
- **No lost events**: if Huddle is closed, the hook saves them and they are loaded when you open it, marked as *deferred*.
- **Maintenance without a terminal**: in Settings you can back up the history, go back to a copy and check the installation. Before repairing anything it shows what will change and asks you to confirm.
- **Ready for several providers**: the core works on canonical events and each AI plugs in through an adapter with a conformance test kit. It reads Claude Code and, experimentally, Codex, Gemini CLI and GitHub Copilot CLI. Connect each one with `huddle install-hooks --provider codex`, `gemini-cli` or `copilot-cli`, no account needed. **[1.1]** Also with a button in Settings → Providers, which shows you the file and the changes before touching anything. Codex also asks you to approve it: in its app, under Settings → Hooks; in the terminal, with `/hooks`. Gemini and Copilot wait for each hook, so every step may take a few tenths of a second longer.
- **Usage limits**: shows what each tool reports, with no estimates. Codex is checked with a button (or `huddle limits codex`); the Claude Code percentage (Pro, Max and Ultra plans) is turned on with `huddle limits claude on`, which uses its status line only if you do not have your own.
- **[1.1] Task sharing (optional, experimental, Windows)**: you write a task on the **Tasks** screen, or Claude proposes it from its own sessions. You approve each one in a Windows dialog, and Codex or Gemini does it in a separate copy of the project, made from the last commit. On that same screen you see the answer and the changes. Agent Huddle does not start Claude, and never applies or pushes the changes. Off by default: turn it on in Settings → Task sharing.
  - **Who does each kind of work:** you choose Codex or Gemini for code and for text, and Codex or Nano Banana for images. If you do not choose, everything goes to Codex. You can change the AI of a task before approving it.
  - **Gemini** is turned on separately: Agent Huddle downloads Google's official program and you only sign in, in your browser.
  - **Nano Banana** (Google's images) is also turned on separately, with your own API key, and costs money: about US$0.04 per image, which Google charges to your key. It makes new pictures from the text of the request; it does not see or edit files of the project.
  - **Before you approve:** AIs make mistakes, so review the changes before you use them. Codex can read other files on your PC and use the network. Google receives what Gemini reads from the project and, depending on your account, its staff may see it: do not use it with confidential data. The limits of each one are in [Security](SECURITY.md) (in Spanish).
  - **What was tested:** with Codex, the flow with the real Claude and Codex programs, but with simulated models. With Gemini, one complete task on a real installation, before the latest changes. Still to be tested on Windows with real accounts: Codex tasks, above all images, the form in Tasks, a real image with Nano Banana, and signing out of Google when you delete Gemini or uninstall.

<table>
<tr>
<td width="68%"><img src="docs/media/detalle.png" alt="Details of a session: who works in it, what each one is doing and its history"></td>
<td><img src="docs/media/celular.png" alt="Phone view with what needs you"></td>
</tr>
<tr>
<td align="center"><sub>Details of a session and its helpers</sub></td>
<td align="center"><sub>Phone view</sub></td>
</tr>
</table>

## Install and use

**Windows:** download **`AgentHuddle-Setup-<version>.exe`** from [Releases](https://github.com/Faree2002/agent-huddle/releases) and run it. The wizard is in Spanish and needs no administrator rights: it shows the changes to the Claude Code settings and **asks before applying them** (with a backup, and without touching other hooks), and adds **Agent Huddle** to the Start menu. It opens in its own window and, when you close it, stays in the system tray. Then use Claude Code as always: sessions show up by themselves. You do not need to uninstall to update: the app downloads and verifies the new version, tells you, and installs it when you confirm or when you quit (or run the new Setup.exe over it). To uninstall: *Settings → Apps → Agent Huddle* (it keeps your history by default; you can ask it to delete it).

**Mac (experimental):** download `macos-arm64` (Apple Silicon) or `macos-amd64` (Intel) from [Releases](https://github.com/Faree2002/agent-huddle/releases), unpack it and run `./huddle setup` in a terminal in that folder. It creates **Agent Huddle** in your user's Applications folder; when you open it, the interface appears in the browser, and *Quit* in the Dock closes it. There is no tray icon, and new versions are installed by hand. The program is not signed with an Apple account: if macOS blocks it, allow it in *System Settings → Privacy & Security → Open Anyway*.

**[1.1] Mac without a terminal (macOS 12 or later):** a single file for Apple Silicon and Intel, ending in `-macos.zip`: unpack it and open **Instalar Agent Huddle**. It is not signed either, so the first time you have to allow it as above. It does not change the settings of your AI tools: you connect them afterwards in Settings → Providers.

**From source** (Go 1.26+, no C compiler; Windows, Linux or macOS): `go build -trimpath -o huddle ./cmd/huddle` and `./huddle setup`.

The `huddle …` commands are typed in a terminal. The installer does not add `huddle` to the PATH: if the terminal cannot find it, use the full path of the program (on Windows, `%LOCALAPPDATA%\Programs\AgentHuddle\huddle.exe`). **[1.1]** The app already shows them with that path, ready to copy.

## How it works and privacy

```
Claude Code ──async hook (exec, no shell)──► huddle hook ──► 127.0.0.1:7357 ──► SQLite + rules ──► window (SSE)
                                                 └── if Huddle is closed ──► spool ──┘
```

- **Zero tokens and no effect on Claude:** it calls no model; the Claude Code hooks are asynchronous, print nothing and always end well. The only exception is task sharing **[1.1]**, which is off by default: each task you approve uses the AI that does it and, if Claude proposed it, its session too.
- **Summaries, not contents, and on your PC:** it stores the tool, the file, the command, the result and the duration, and also an excerpt (up to 500 characters) of what you write to the agent, of its final message and of errors. Secrets are redacted by pattern, with no guarantee of catching them all. It does not store file contents or full outputs. Data is deleted after 30 days.
- **No cloud of its own:** Agent Huddle does not send your history anywhere. On Windows it asks GitHub for new versions; turn it off in Settings → Updates. **[1.1]** If you use task sharing, the AI that does each task receives the request and what it reads from the project; tasks that left changes are kept until you delete them.
- **Safe by default:** ingest only accepts local connections with a token; strict CSP; phone mode asks for a code and blocks repeated attempts.
- **Tested:** tests with `-race`, `go vet`, staticcheck and a conformance kit for adapters on every push. Compatible with Claude Code 2.1.325 and 2.1.332; Codex 0.154.0, Gemini CLI 0.45.2 and Copilot CLI 1.0.69 (experimental).

[Security](SECURITY.md) (in Spanish)

## Independent project

Agent Huddle is an independent project: it is not made or endorsed by Anthropic, OpenAI, Google or GitHub. Each AI works through its official program, with your own account. The usage is yours and follows your terms with each company. Claude and Claude Code are trademarks of Anthropic; the other names are trademarks of their owners.

## License

[MIT](LICENSE) © 2026 Fabricio Pereira. The icon is in [`assets/branding/`](assets/branding/).
