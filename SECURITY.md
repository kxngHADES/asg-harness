# Security Policy

ASG is a coding agent that runs commands and edits files on your machine. A weakness in ASG becomes a weakness on your machine. Security reports are our top priority, and we take every one seriously.

## Supported Versions

ASG is under active development. Security fixes go into the **latest release** and are not backported.

| Version                        | Supported          |
| ------------------------------ | ------------------ |
| Latest release                 | :white_check_mark: |
| `main` branch (unreleased)     | :white_check_mark: (best effort) |
| Any older release              | :x:                |

If you are on an older release, upgrade before you report. The issue may already be fixed. See the [changelog](https://asg-harness.ndaedzo.com/changelog/) and [releases](https://github.com/kxngHADES/asg-harness/releases).

## Reporting a Vulnerability

**Do not open a public GitHub issue, discussion or pull request for a security problem.**

Report privately through GitHub:

1. Go to the [Security tab](https://github.com/kxngHADES/asg-harness/security) of the repository.
2. Click **Report a vulnerability**.
3. Fill in the advisory form.

Please include:

- The ASG version (`asg --version`), your OS and architecture, and how you installed it (install script, release binary, built from source, desktop app or mobile app)
- The model provider in use (Ollama, Anthropic, OpenAI, OpenRouter, Groq, LM Studio or another OpenAI-compatible endpoint), if it matters
- The mode (build, plan, ask or loop), and whether YOLO mode was on
- Clear steps to reproduce, with a minimal repo, prompt, skill or file if possible
- What an attacker gains, such as running code, reading files or getting past an approval
- Any fix you have in mind

### What to expect

| Step                         | Target time                  |
| ---------------------------- | ---------------------------- |
| Acknowledge your report      | Within 3 working days        |
| First assessment and severity | Within 7 working days       |
| Fix for critical/high issues | Aim for within 30 days       |
| Fix for medium/low issues    | Next planned release         |

We will keep you updated, agree a disclosure date with you, and publish a GitHub Security Advisory (with a CVE where it applies) once a fix ships. Unless you ask us not to, we will credit you in the advisory and the changelog.

ASG is a free, open-source project. We do not run a paid bug bounty.

## Scope

### In scope

The approval gate is ASG's core security promise. Anything that weakens it is in scope, including:

- **Getting past the approval gate:** a command runs, or a file is written, outside the working directory without a `y/a/g/n` prompt while YOLO mode is **off**
- **Permission bugs:** an "always allow" (`a`) grant applies more widely than the call type and project it was given for, or `/permissions` fails to revoke it
- **Prompt injection that crosses the gate:** content in repo files, web pages, tool output, pasted images or memory notes that makes ASG act without approval, or hides from the user what it is about to do
- **Plan and ask modes writing anything:** these modes are read-only, so any write, command or network side effect counts
- **Skill install issues:** path traversal, writing outside the skills folder, or code running at install time when installing a `SKILL.md` skill from GitHub, a URL or a folder
- **Secret leaks:** API keys or other credentials showing up in logs, `.asg/work/` run logs, `~/.asg/memory/`, crash output, or requests to the wrong provider
- **Desktop and mobile companion link:** missing or weak pairing and authentication, other devices on the local network connecting to or controlling a session, or unencrypted traffic carrying commands, code or secrets
- **Install and update chain:** the install script, release binaries or `checksums.txt` being open to tampering, or the updater fetching unverified code
- **Memory-safety or injection bugs** in the CLI, desktop app or mobile apps
- **The website** (`asg-harness.ndaedzo.com`): XSS, content injection or anything that could change the install command shown to users

### Out of scope

- **Anything done with YOLO mode on.** YOLO mode (`Ctrl+Y`) turns off the approval gate on purpose. Actions taken in YOLO mode are expected behaviour, though a bug that switches YOLO on without the user doing it **is** in scope.
- Actions the user approved at the prompt, when the prompt showed accurately what would happen
- Harmful output from a model that ASG did not act on without approval. Report model behaviour to the model provider.
- Weaknesses in third-party providers, Ollama or other upstream tools, unless ASG uses them in an unsafe way
- Skills the user chose to install that do exactly what they say they do. Review a skill before you install it.
- The iOS build being unsigned and the Android APK being a direct download. These are known and documented. Tampering with those files in our release pipeline is in scope.
- Attacks that need an attacker to already have local access to your user account
- Missing security headers or best-practice notes with no real way to exploit them
- Denial of service through very large prompts or repos, or by spending your own provider quota

## Safe Harbour

We will not take legal action against you, or ask anyone else to, for security research that:

- Is done in good faith and follows this policy
- Uses only your own machines, accounts, repos and API keys
- Does not touch other people's data or devices, including other devices on a shared network
- Gives us reasonable time to fix the issue before you disclose it

If you are not sure whether something is allowed, ask in your report first.

## Using ASG Safely

Some advice for users:

- **Keep YOLO mode off** unless you are in a throwaway environment such as a container or VM.
- **Read before you approve.** Be careful with `a` (always allow). Review grants now and then with `/permissions`.
- **Treat untrusted repos, issues and web pages as untrusted input.** They can contain instructions aimed at the agent.
- **Read a skill's `SKILL.md`** and any scripts it ships before installing it from GitHub or a URL.
- **Check downloads.** Before running a release binary, compare its SHA-256 against `checksums.txt`. If you would rather not pipe a script into `sh`, download the install script and read it first, or install from a release binary.
- **Pair the mobile app only on networks you trust.** Avoid public or shared Wi-Fi.
- **Keep API keys out of your repos.** Use environment variables or ASG's config, and rotate a key if you think it was exposed.
- **Use local models (Ollama, LM Studio)** when code must not leave your machine.

---

Thank you for helping keep ASG and its users safe.
