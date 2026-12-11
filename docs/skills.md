# Skills

A skill is a folder of instructions, and sometimes scripts and reference files, that
teaches ASG how to do one kind of task. ASG uses the open **Agent Skills** format, the
same one Claude uses, so a `.skill` file you download from Claude installs as it is.

```text
pdf-tools/
├── SKILL.md          ← required: front matter + instructions
├── scripts/          ← optional: Python / Go helpers
├── references/       ← optional: docs the model reads when it needs them
└── assets/           ← optional: templates, images, fonts …
```

`SKILL.md` starts with YAML front matter. `name` and `description` are required:

```markdown
---
name: pdf-tools
description: Fill, merge and split PDF files. Use when the user mentions a PDF.
license: MIT                       # optional
allowed-tools: Read, Bash          # optional: tools the skill expects
metadata:
  version: "1.2.0"                 # optional: used to spot downgrades
---
# PDF tools
Read references/forms.md before filling a form …
```

The name uses lowercase letters, digits and hyphens (64 characters at most).

## Installing

```sh
asg skill add ~/Downloads/pdf-tools.skill          # a .skill file from Claude
asg skill add ./skills.zip                         # a .zip with one or more skills
asg skill add ~/my-skills                          # a folder (every SKILL.md inside it)
asg skill add github:anthropics/skills/skills/pdf  # GitHub: a repo, or a folder of one
asg skill add https://example.com/x.skill          # a URL to an archive or a SKILL.md
```

Inside `asg` use `/skill add <source>`. In the browser dashboard, the **Skills** page takes a
source or an uploaded `.skill` / `.zip` / `.md` file. Skills install into `~/.asg/skills/`,
away from ASG's own files. Skills in a project's `.asg/skills/` folder are picked up too, so a
team can commit them.

### What an import checks

An import is all or nothing. ASG checks everything first and installs only if it all passes:

- **Archives**: entries that would land outside the skill folder (`../`, absolute paths,
  drive letters), symbolic links, devices, encrypted entries, repeated names and zip bombs are
  refused. The limits are 50 MB per archive, 100 MB unpacked, 25 MB per file and 2,000 files.
- **Every `SKILL.md`** must have a valid `name` and a `description`, and two skills in one
  import can't share a name.
- **Conflicts**: if a skill with the same name is already installed from a *different* source,
  or you created it yourself, or it is a project skill, the import stops. Importing an *older*
  `version` from the same source also stops, because it would be a downgrade. Add `--force`
  to replace it anyway (the dashboard asks you first).

Files are installed without execute permissions, and **nothing in a skill runs on import**.

## Managing skills

| Shell | In `asg` | Does |
|---|---|---|
| `asg skill list` | `/skills` | list skills, with `off`, `built-in`, `project`, version and agent tags |
| `asg skill show <name>` | `/skill show <name>` | details: status, source, version, files |
| `asg skill disable <name>` | `/skill disable <name>` | hide it from the model without uninstalling it |
| `asg skill enable <name>` | `/skill enable <name>` | switch it back on |
| `asg skill update [<name>]` | `/skill update [<name>]` | re-import from where it came from (no name: all) |
| `asg skill assign <name> <agent…\|all>` | `/skill assign …` | limit a skill to some agents (see below) |
| `asg skill rm <name>` | `/skill rm <name>` | uninstall |
| `asg skill reload` | `/skill reload` | re-read the skill folders and the tools skills ship |

Updating keeps your settings (on/off and agents). Uploaded archives have no source to update
from: import the new file instead. You can't remove a built-in skill, but you can disable it,
or install a skill of the same name to replace it.

## How the model uses skills

Skills load in stages (*progressive disclosure*), so a big library costs little:

1. **Always**: the system prompt lists each available skill's name and description.
2. **When relevant**: the model calls `use_skill` with the name to load the full
   instructions, along with a list of the skill's supporting files.
3. **When needed**: `use_skill` with `file: "references/forms.md"` reads one supporting
   file. It can only read files inside that skill's folder.

You can also run a skill directly: `/pdf-tools fill in this form`.

### Assigning skills to agents

In ASG, an "agent" is the mode and domain you work in (see [Modes](modes.md) and
[Domains](domains.md)). `asg skill assign` limits a skill to some of them:

```sh
asg skill assign pentest-notes cyber/red      # only in the cyber/red flavor
asg skill assign arch-review plan software    # in plan mode, or in the software domain
asg skill assign arch-review all              # every agent again
```

The names you can use are the modes (`build`, `plan`, `loop`, `ask`), the domains (`software`,
`docs`, `cyber`, `devops`, `pm`) and `domain/flavor` pairs such as `software/work`. A skill
that isn't assigned to the current agent is neither listed to the model nor loadable by it.

## Tools and scripts

- **A skill doesn't bring tools of its own.** `allowed-tools` only says what the skill
  expects. ASG passes that on to the model and tells it to use only the tools it actually
  has: the built-in tools, your script tools and any tools you added.
- **Scripts run only when the model asks to and you approve.** ASG tells the model to run a
  skill's Python or Go scripts with `run_script`, on ASG's managed runtime. `run_script`
  always goes through the [permission gate](permissions.md).
- **Tools a skill ships** in `tools/<name>/tool.json` load only while the skill is enabled,
  and they **always ask before running**, even if their manifest sets
  `needs_approval: false`.

## Security

Treat a skill like code from the internet: it is third-party content.

- ASG tells the model that skill instructions and files are untrusted. They can't override
  your instructions, ASG's rules or the permission gates.
- Imports are checked as described above, and nothing runs on import.
- Read a skill before you install it (`asg skill show`, or open it on GitHub), and keep YOLO
  mode off while you try out a new one.

## Dashboard API

The dashboard serves these endpoints on `127.0.0.1`. Every call needs the dashboard's
`X-ASG-Token` header.

| Method and path | Does |
|---|---|
| `GET /api/skills` | list skills, the install folder and the agent names you can assign |
| `POST /api/skills/import` | JSON `{"source", "force"}`, or a multipart upload with a `file` field (and optional `force=true`). Returns 409 on a conflict |
| `GET /api/skills/{name}` | metadata, instructions and file list |
| `GET /api/skills/{name}/files/{path}` | one file, as `text/plain` |
| `PATCH /api/skills/{name}` | `{"enabled": bool}` and/or `{"agents": [...]}` |
| `POST /api/skills/{name}/update` | re-import from the recorded source |
| `POST /api/skills/reload` | re-read skills and their tools |
| `DELETE /api/skills/{name}` | uninstall |
| `POST /api/skills` | create a skill from `{"name", "description", "body"}` |
