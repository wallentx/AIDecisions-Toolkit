# AIDecisions-Toolkit

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/aid-overview-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/aid-overview-light.svg">
  <img alt="Without AID versus with AIDecisions-Toolkit" src="docs/assets/aid-overview-light.svg" width="100%">
</picture>

`AIDecisions-Toolkit` (`AID`) gives coding agents compiled Go tools and
Decisions API checks that return structured probabilities. The suite supports
OpenAI, Google Gemini, NVIDIA, TypeSafe, SubQ, Celeris, Fastino, OpenRouter,
and LiteLLM. Every command runs directly in a terminal, and `AID --init`
installs matching `SKILL.md` skills and registers the `aid` stdio MCP server
(`AID --mcp`) in Codex, Claude Code, Cursor, Gemini CLI, Antigravity, OpenCode,
and GitHub Copilot so your agents already know when and how to invoke each tool
for you.

| Tool | What it gives the agent |
| --- | --- |
| `AID.diff` | Evaluates a diff against named yes/no probability checks via native Decisions APIs |
| `AID.pr` | It collects PR evidence and can assess who needs to act next with `--assess`. |
| `AID.pr-delta` | Reports what changed on a pull request since a reviewer's last review (head relation, hunk delta, threads, CI, and stack state) |
| `AID.review-queue` | Lists open pull requests awaiting review, tagged `new` or `re_review` with each `pr-delta` verdict |
| `AID.ci` | Collects attempt-pinned GitHub Actions job failures, annotations, redacted log excerpts, and artifact metadata |
| `AID.runtime` | Inspects Linux and Android AArch64 ELF files in-process and returns a 4 KiB static-fact packet |
| `AID.discover` | Prepares redacted session-history evidence so the current agent can identify new tool candidates |

## Install a release

Download the native ZIP matching your OS and architecture from
[GitHub Releases](https://github.com/wallentx/AIDecisions-Toolkit/releases).
Extract it, keep all executables together in one directory on `PATH`, and run
`AID --init` to install both agent skills and MCP client configuration.
Archives include checksums and build provenance.

Termux users build from source using the commands below. `AID.runtime` inspects
files on Linux and Android hosts, and builds on other platforms return an
explicit unavailable result.

## Build on this device

Run `./install.sh` to build and install the complete suite to `~/.local/bin`,
then run `AID --init` to configure skills and MCP across your local coding
agents. The build script requires Go and prints a `PATH` setup command when
needed. To choose another directory, run
`INSTALL_DIR=/absolute/path/to/bin ./install.sh`.

Run these commands from the `AIDecisions-Toolkit` directory to build into
`./dist`:

```sh
go run ./cmd/aid-build
./dist/AID --list
./dist/AID.diff --example --dry-run --provider gemini --model gemini-decision-2
```

Use a currently supported Go toolchain (language minimum: Go 1.26). Each device
builds native binaries locally. On Windows, use `dist\AID.exe` and
`dist\AID.diff.exe`. On Termux, use the native Go/C toolchain and its default
CGO setting. Running the built executables requires no Go toolchain. Discovery
uses Reflect for native history and optional Python for a `.py` helper, while
importing normalized scan JSON needs neither dependency.

Keep `AID` and its tool executables together in the same directory. Add that
directory to `PATH`, or build directly into your binary directory with
`go run ./cmd/aid-build --out DIRECTORY`.

## Suite commands

| Command | Result |
| --- | --- |
| `AID -c`, `AID --config` | The interactive menu selects the Decisions provider, model, endpoint, key-file path, timeout, and output format. |
| `AID -i`, `AID --init` | Open the interactive picker to install or update agent skills and MCP configuration |
| `AID --mcp` | Serve cached tool collectors and `pr_delta` to an MCP client over stdio ([docs/mcp.md](docs/mcp.md)) |
| `AID -l`, `AID --list` | List tools and descriptions |
| `AID -v`, `AID --version` | Show suite and individual executable versions |
| `AID -u`, `AID --update` | Fetch release source, build locally, and replace installed binaries |
| `AID -b`, `AID --build` | Print the new-tool intake template for an agent or user |
| `AID completion SHELL` | The launcher generates a completion script for the entire suite. |
| `AID -h`, `AID --help` | Show usage |

`--init` follows Reflect's provider-selection and review/apply pattern and
writes nothing until you confirm the plan. `--build` prints the design intake,
whereas `go run ./cmd/aid-build` compiles the source tree. `--list` and
`--version` accept `--json`.

## Terminal colors and completion

Help, status messages, and human-readable reports use color on supported
terminals. Set `NO_COLOR=1` to turn color off. JSON, generated scripts, and
redirected output stay plain.

In Bash, run `source <(AID completion bash)` to enable Tab completion for
the launcher and every tool. The [shell setup guide](docs/usage.md#shell-completion)
also covers Zsh, Fish, and PowerShell.

## Use AID.diff

Before the first assessment, run `AID -c` to choose a provider and model.
You can select `gemini` and
`gemini-decision-2`, choose `nvidia` and `nvidia/nemotron-3.5-decision-8b`, or browse
model IDs under `openrouter`. Enter `s` to save the settings in
`${XDG_CONFIG_HOME:-~/.config}/AID/config.yml`. Run `AID.diff --example --dry-run`
to check the selected endpoint and model locally before sending a diff.

```sh
AID.diff --example --dry-run
AID.diff --provider openai --model gpt-6-luna --staged
AID.diff --provider typesafe --model jev-latest --staged
AID.diff --provider gemini --model gemini-decision-2 --staged
AID.diff --provider nvidia --model nvidia/nemotron-3.5-decision-8b --staged
AID.diff --provider openrouter --model ~typesafe/jev-latest --staged
AID.diff --provider litellm --model jev --endpoint http://127.0.0.1:4000 --staged
git diff --no-ext-diff --no-textconv | AID.diff
AID.diff --diff change.diff --context 'Public REST API'
```

The suite starts with no Decisions provider or model selected. You can also
pass `--provider` and `--model` for a single request. The same selection applies to `AID.pr --assess`.
Ordinary evidence collection works without a model. For live requests, set the environment
variable named in the menu or use `k` to specify the path to a key file.
The environment variable takes precedence. The CLI prints JSON for pipes
and a table in a terminal. The [provider guide](docs/usage.md) describes
the available models, API access, and configuration overrides.

## Collect pull-request and review-queue evidence

For a one-line answer, run `AID.pr PR_URL --has-findings --text`.
An open thread or active change request gives you `Yes` without a model call.
If review text needs interpretation, the [short check](docs/pr.md#quick-check)
returns `Unknown` and suggests `--assess`.

Before approving, run `AID.pr PR_URL --findings --text`. GitHub can show
`APPROVED` while conversations remain open. The [findings view](docs/pr.md#before-approving)
lists those threads with their locations, links, and reply status. It needs
only GitHub access.

```sh
AID.pr --repo OWNER/REPO --pr 42 --findings --text
AID.pr --repo OWNER/REPO --pr 42 --json
AID.pr --repo OWNER/REPO --pr 42 --assess --text
AID.pr-delta --repo OWNER/REPO --pr 42 --text
AID.review-queue --text
```

Use [`AID.pr --assess`](docs/pr.md#who-needs-to-act-next) to see who needs
to act on a PR. It combines GitHub's review and merge state with at most one
Decisions request containing bounded excerpts of reviews, comments and replies.
The report includes fixes, follow-ups, missing replies, and conversations
that still need resolution.

All three GitHub PR tools reuse your installed `gh` authentication and perform
read-only API requests without posting comments or approving changes. Inspect
incomplete sources and freshness drift before relying on a snapshot. See
[pull-request evidence](docs/pr.md), [review queue](docs/review-queue.md), and
[MCP server](docs/mcp.md).

## Collect CI failure evidence

```sh
AID.ci --repo OWNER/REPO --run 123 --attempt 2 --json
AID.ci https://github.com/OWNER/REPO/actions/runs/123 --json
AID.ci --repo OWNER/REPO --run 123 --attempt 2 --dry-run
```

The tool reuses `gh` and the shared GitHub transport to pin one run attempt,
collect jobs, annotations, and bounded log excerpts, and report run-wide
artifact metadata separately. Missing logs and truncated evidence remain
visible. See [CI evidence and limitations](docs/ci.md).

## Inspect static runtime facts

```sh
AID.runtime --json /absolute/path/to/binary
AID.runtime --host-manifest host.json --json /absolute/path/to/binary
```

The tool reads AArch64 ELF files in-process without launching external
inspectors. It returns declarations, hashes, explicitly allowlisted host/path
observations, and unknowns in a packet capped at 4 KiB. See
[static runtime facts and manifest format](docs/runtime.md).

## Prepare discovery evidence

```sh
AID.discover --all-projects --days 365 --dry-run
AID.discover --input scan.json --all-projects --days 365
```

Discovery requires no API key and returns bounded JSON plus snapshot references
so the current agent can assess recurring workflows and obtain independent
review. See [discovery usage and privacy](docs/discover.md).

## Documentation

Read [Configuration and usage](docs/usage.md),
[MCP server](docs/mcp.md),
[Review queue](docs/review-queue.md),
[Pull-request evidence](docs/pr.md),
[CI evidence](docs/ci.md),
[Static runtime facts](docs/runtime.md),
[Discovery usage](docs/discover.md),
[Adding tools and releases](docs/development.md),
[Intake template](internal/intake/template.md), and
[v0.1.0 release notes](docs/releases/v0.1.0.md) for detailed contracts.
