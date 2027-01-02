# Code signing policy

**Status: not signed yet.** The Windows files of Agent Huddle carry no Authenticode signature today. We plan to apply to the [SignPath Foundation](https://signpath.org/), which signs open source projects for free. This page describes how signing would work, and will be updated with the result. Agent Huddle has no affiliation with SignPath.

<!-- Only after SignPath Foundation accepts the project, replace the paragraph above with:
Free code signing provided by [SignPath.io](https://about.signpath.io/), certificate by [SignPath Foundation](https://signpath.org/).
-->

## What would be signed

Only files built from this repository by its [release workflow](../.github/workflows/release.yml), on GitHub-hosted machines:

- `AgentHuddle-Setup-<version>.exe`, the Windows installer.
- `huddle.exe` and `huddlew.exe`, the program it installs, also included in the Windows zip.

All of them carry the product name "Agent Huddle" and the version of the release. Third-party files are not signed in our name. macOS files are not covered.

## Roles

| Role | Who |
|---|---|
| Committers and reviewers | [Faree2002](https://github.com/Faree2002) |
| Approvers | [Faree2002](https://github.com/Faree2002) |

Agent Huddle is maintained by one person. Contributions from anyone else go through a pull request that the maintainer reviews before merging. Every signing request needs the manual approval of an approver, release by release.

## Privacy

Agent Huddle has no servers of its own, no accounts and no telemetry. Your history stays on your PC. It connects to other systems only in these cases:

- **Updates (Windows, on by default):** it asks GitHub for new versions and downloads them from there. Nothing from your history is sent; GitHub sees your IP address, as in any visit. You can turn it off in *Ajustes → Actualizaciones*. [GitHub privacy statement](https://docs.github.com/en/site-policy/privacy-policies/github-general-privacy-statement).
- **Usage limits of Codex (only when you ask):** it asks the Codex program installed on your PC, which uses your own OpenAI account.
- **Task sharing (1.1, off by default):** each task you approve is done by Codex or Gemini with your own account. OpenAI or Google receives the request and what the AI reads from the project. Turning on Gemini downloads Google's official program. [OpenAI privacy policy](https://openai.com/policies/privacy-policy/), [Google privacy policy](https://policies.google.com/privacy).
- **Phone access (off by default):** it shows the interface to devices on your local network that enter the access code. That connection is not encrypted.

What is stored, for how long, and the known limits are in the [README](../README.en.md#how-it-works-and-privacy) and in the [security policy](../SECURITY.md) (in Spanish).

## Changes to your system

The installer needs no administrator rights. It installs for your user only, and shows the changes to the Claude Code settings and asks before making them. To uninstall, go to *Settings → Apps → Agent Huddle*: it removes the program, its shortcuts and its hooks, and lets you choose whether to keep your history.

## Checking a download today

Releases from 0.5.1 on include `SHA256SUMS.txt` and its [minisign](https://jedisct1.github.io/minisign/) signature, `SHA256SUMS.txt.minisig`. The public key is in [`internal/update/minisign.pub`](../internal/update/minisign.pub):

```
minisign -V -p minisign.pub -m SHA256SUMS.txt
```

Then compare the SHA-256 of your file with the one in the list. The app does both checks before it installs an update.

## Reporting a problem

To report a vulnerability or a suspicious file, use *Report a vulnerability* in the [Security tab](https://github.com/Faree2002/agent-huddle/security). Once signing is active, misuse of the certificate can also be reported to support@signpath.io.
