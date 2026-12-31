# AIDecisions-Toolkit configuration and usage

Configuration lives at `${XDG_CONFIG_HOME:-~/.config}/AID/config.yml`. AID also
accepts `AID_CONFIG` or `--config PATH`. Initialization creates a default file
if none exists, and existing configuration files are preserved.

## Shell completion

Keep `AID` on your `PATH`. Each script registers the launcher and all seven
tools. Completion uses local command metadata, so pressing Tab makes no API
calls. For example, type `AID.diff --provider gemini --model ` and press Tab
to see Gemini model IDs.

Run the matching command in your shell, or add it to the indicated startup
file to load completions in future sessions.

| Shell | Command | Startup file |
| --- | --- | --- |
| Bash | `source <(AID completion bash)` | `~/.bashrc` |
| Zsh | `source <(AID completion zsh)` | `~/.zshrc`, after `compinit` |
| Fish | `AID completion fish \| source` | `~/.config/fish/config.fish` |
| PowerShell | `AID completion powershell \| Out-String \| Invoke-Expression` | `$PROFILE` |

The launcher also accepts `--completion`. Set `NO_COLOR=1` or `TERM=dumb`
to disable colors. AID checks each stream independently, so redirecting a
report keeps it plain while diagnostics can still use color in the terminal.

## Choosing a provider

A fresh installation has no Decisions provider or model selected. Run `AID -c`
or `AID --config` in a terminal. Enter a provider number or ID, then pick
a listed model or enter a custom ID. Enter keeps a previously saved selection.
The menu works offline. If either setting is missing, `AID.diff` exits 2
with setup instructions before reading the diff, credentials, or network.
Evidence collection works without a model. The optional [`AID.pr --assess`](pr.md#who-needs-to-act-next) mode uses the selected provider and model. The editor preserves `tools.pr` overrides when switching profiles.

- The `p` and `m` keys change the provider and model. Switching providers loads
  that provider's saved profile. Save edits with `s` before switching.
- The `e` key edits the endpoint. The `k` key sets a key-file path, such as
  `~/keys/nvidia`. Relative paths use the config directory. Enter `-` to
  reset an endpoint or clear a key-file path.
- The `t` and `o` keys edit the suite timeout and output format.
- If `tools.diff` has its own routing settings, the menu preserves them by
  default. When a provider switch would reassign a tool-specific model,
  endpoint, or key file, the editor pins the tool to its previous provider.
  Press `d` to remove the tool's provider, model, endpoint and key-file
  overrides on save. Other tool settings keep their values.
- Enter `s` to save or `q` to cancel. The editor writes a private file and
  checks for changes made since the menu opened. It accepts regular YAML
  files with plain mappings. Edit files with aliases or merges directly.

`AID -c --config PATH` edits a specific file. The existing `--config PATH`
option still selects a file before or after another launcher action.
The editor saves `global.provider` and the selected model under
`providers.<id>.model`. When you switch providers, it moves legacy global
model and endpoint settings to the previous provider's profile if needed.

```sh
AID -c
AID.diff --example --dry-run
```

The preview uses the same routing and question encoding as live requests.
The example below selects Gemini Decision 2 and saves other models for use
with `--provider`.

```yaml
version: 1
global:
  provider: gemini
  timeout_seconds: 30
  output: auto
providers:
  openai:
    model: gpt-6-luna
    api_key_file: "~/.ssh/tokens/openai"
  typesafe:
    api_key_file: "~/.ssh/tokens/typesafe"
    model: jev-latest
  gemini:
    api_key_file: "~/.ssh/tokens/gemini"
    model: gemini-decision-2
  nvidia:
    api_key_file: "~/.ssh/tokens/nvidia"
    model: nvidia/nemotron-3.5-decision-8b
  openrouter:
    api_key_file: "~/.ssh/tokens/openrouter"
    model: "~typesafe/jev-latest"
  litellm:
    api_key_file: "~/.ssh/tokens/litellm"
    endpoint: "http://127.0.0.1:4000"
    model: jev
updates:
  repository: "wallentx/AIDecisions-Toolkit"
  install_dir: "" # Empty means the current AID executable directory
tools:
  diff:
    checks_file: ""
    context: ""
```

Every `api_key_file` entry stores a **file path** and never a raw secret key.
Provider-specific environment variables take precedence over key files.

## Supported Decisions providers

The Go client supports text input with predicate, choice, and score
questions. OpenRouter provides a shared endpoint for multiple models.
LiteLLM uses your gateway's endpoint and deployment name.

| Provider ID | Native / Gateway | Example model ID | Default endpoint | Auth header & environment variable |
| --- | --- | --- | --- | --- |
| `openai` | Native | `gpt-6-luna` | `https://api.openai.com/v1/decisions` | `Authorization: Bearer` via `OPENAI_API_KEY` |
| `typesafe` | Native (System One) | `jev-latest` | `https://api.typesafe.ai/v1/systemone` | `Authorization: Bearer` via `TYPESAFE_API_KEY` |
| `gemini` | Native (`v1beta`) | `gemini-decision-2` | `https://generativelanguage.googleapis.com/v1beta/decisions` | `x-goog-api-key` via `GEMINI_API_KEY` |
| [`nvidia`](https://build.nvidia.com/nvidia/nemotron-3.5-decision-8b/apireference) | Native (System One) | `nvidia/nemotron-3.5-decision-8b` | `https://integrate.api.nvidia.com/v1/systemone` | `Authorization: Bearer` via `NVIDIA_API_KEY` |
| [`subq`](https://docs.subq.ai/endpoints/decisions-api/) | Native (System One) | `subq-snap-1.3` | `https://api.subq.ai/v1/systemone` | `Authorization: Bearer` via `SUBQ_API_KEY` |
| [`celeris`](https://docs.celeris.ai/decisions) | Native (System One) | `celeris-1.1-decision` | `https://inference.celeris.ai/celeris-1-decision/v1/systemone` | `Authorization: Bearer` via `CELERIS_API_KEY` |
| [`fastino`](https://docs.fastino.ai/quickstart) | Native (System One) | `fastino/GLiDE` | `https://api.fastino.ai/v1/systemone` | `X-API-Key` via `FASTINO_API_KEY` |
| `openrouter` | Native (multi-model) | `~typesafe/jev-latest` | `https://openrouter.ai/api/v1/decisions` | `Authorization: Bearer` via `OPENROUTER_API_KEY` |
| `litellm` | Optional gateway | Explicit required | Explicit required (`/v1/decisions` default path, `/v1/systemone` supported) | `Authorization: Bearer` via `LITELLM_API_KEY` |

[Gemini Decision 2](https://aistudio.google.com/docs/decisions-api#calibration-migration)
uses the Gemini endpoint above. The menu offers both `gemini-decision-2` and
`gemini-decision-1`. Decision 2
can return probabilities of 0 and 1 and uses a different score-confidence
calculation. Recheck application thresholds on labeled examples when switching.

[NVIDIA's hosted service](https://build.nvidia.com/nvidia/nemotron-3.5-decision-8b/modelcard)
requires preview access. The OpenRouter menu also includes
`nvidia/nemotron-3.5-decision-8b`, its `:free` variant and
`google/gemini-decision-2`. These routes use `OPENROUTER_API_KEY`.

The menu includes selected [OpenRouter catalog](https://openrouter.ai/api/v1/models?output_modalities=decisions)
IDs for Bison, Elephant, Clef, Clef Omni, Liquid, Microsoft, Drex Max,
Luna, Decider, Decider Flash, and Jev. You can enter other compatible IDs.
Model availability depends on the service and account. The default
[OpenRouter v1 route](https://openrouter.ai/blog/announcements/decisions-api-v1/)
accepts the existing question format. Explicit `/api/alpha/decisions` and
`/v1/systemone` endpoints keep their paths.

### Precedence and credential isolation

A provider and model must come from configuration or explicit flags. A key
alone cannot select a provider. A one-off `--provider` uses the matching
profile's saved model when available. Otherwise also pass `--model`.

For the resolved provider `P`, `model` and `endpoint` resolve in order:

1. CLI flags (`--model`, `--endpoint`)
2. `tools.<tool>` (`model`, `endpoint`), when `tools.<tool>` targets `P`
3. `providers.<P>` (`model`, `endpoint`)
4. `global` (`model`, `endpoint`), when `global` targets `P`
5. The provider endpoint from the table above applies only to the endpoint.

Switching `--provider` on the command line or under `tools.diff.provider`
automatically drops un-overridden `global` model, endpoint, and `api_key_file`
values bound to another provider. `OPENAI_API_KEY` and `global.api_key_file`
apply only to OpenAI. Relative paths in YAML
resolve relative to `config.yml`, and `~/` expands to the user home directory.

## Equivalent AID.diff invocations

```sh
AID.diff --provider openai --model gpt-6-luna --staged
AID.diff --provider typesafe --model jev-latest --staged
AID.diff --provider gemini --model gemini-decision-2 --staged
AID.diff --provider nvidia --model nvidia/nemotron-3.5-decision-8b --staged
AID.diff --provider openrouter --model google/gemini-decision-2 --staged
AID.diff --provider litellm --model jev --endpoint http://127.0.0.1:4000 --staged
```

Pass `--dry-run` to any command above to inspect the resolved `provider`,
`endpoint`, `model`, and translated wire `request` JSON without reading
credentials or making network calls:

```sh
AID.diff --provider gemini --model gemini-decision-2 --example --dry-run
AID.diff --provider nvidia --model nvidia/nemotron-3.5-decision-8b --example --dry-run
```

## Canonical question types and Go usage

The `internal/decisions` package exposes a canonical `Evaluator` interface
supporting three question types across all providers:

1. `predicate` (alias `noul`): Estimates a yes/no probability in `[0, 1]`. TypeSafe and Gemini adapters translate `predicate` to wire `noul` (`criteria: {true, false}` on TypeSafe; `criteria: {true_description, false_description}` on Gemini) and normalize responses back to `type: "predicate"` with `probability`.
2. `choice`: Selects from 2 to 255 typed `ChoiceOption` values (`StringChoice` or `BoolChoice`), returning the selected `choice`, ordered `choice_probabilities`, and `confidence`. Boolean choices preserve their `bool` type across all providers.
3. `score`: Evaluates an ordered rubric of `ScoreLevel` definitions indexed from `0`, returning the probability-weighted `score`, ordered `score_probabilities`, and `confidence`.

The same canonical predicate request runs unchanged against OpenAI, TypeSafe,
and Gemini and normalizes into the same `Answer` shape:

```go
req, err := decisions.BuildRequest(
	diffText,
	"", // Each client below specifies its model.
	decisions.Checks{"changes_behavior": "Does this diff change observable runtime behavior?"},
)
if err != nil {
	return err
}

for _, client := range []decisions.Client{
	{Provider: decisions.ProviderOpenAI, Model: "gpt-6-luna", APIKey: os.Getenv("OPENAI_API_KEY")},
	{Provider: decisions.ProviderTypeSafe, Model: "jev-latest", APIKey: os.Getenv("TYPESAFE_API_KEY")},
	{Provider: decisions.ProviderGemini, Model: "gemini-decision-2", APIKey: os.Getenv("GEMINI_API_KEY")},
} {
	answers, err := client.Decide(ctx, req)
	if err != nil {
		return err
	}
	fmt.Println(client.Provider, *answers["changes_behavior"].Probability)
}
```

## Provider capability matrix and limitations

| Capability | OpenAI (`openai`) | TypeSafe Jev (`typesafe`) | Google Gemini (`gemini`) | OpenRouter (`openrouter`) | LiteLLM (`litellm`) |
| --- | --- | --- | --- | --- | --- |
| Wire protocol | `POST /v1/decisions` | `POST /v1/systemone` | `POST /v1beta/decisions` | `POST /api/v1/decisions` (or `/api/v1/systemone`) | `POST /v1/decisions` (or `/v1/systemone`) |
| `predicate` / `noul` | Yes (`predicate`) | Yes (`noul`) | Yes (`noul`) | Yes (`noul`) | Yes |
| Predicate `criteria` (`true`/`false` descriptions) | Unsupported (explicit error) | Yes (`true`, `false`) | Yes (`true_description`, `false_description`) | Yes (`true`, `false`) | `/v1/systemone` only; rejected on `/v1/decisions` |
| Predicate `confidence` in response | Omitted (`nil`) | Omitted (`nil`) | Returned (`[0, 1]`) | Preserved when returned by routed model | Omitted on `/v1/decisions` |
| `choice` (2 to 255 options) | Yes (`string` and `bool`, including `"true"` + `true`) | Yes (`string` and `bool`; rejects `"true"` + `true` collision) | Yes (`string` and `bool`; rejects `"true"` + `true` collision) | Yes (`string` and `bool`; rejects `"true"` + `true` collision) | Yes (`string` and `bool`; rejects `"true"` + `true` collision) |
| `score` rubric levels | 2 to 10 levels | 2 to 10 levels | 2 to 255 levels | 2 to 255 levels (model-dependent upstream) | 2 to 10 levels |
| Questions per request | 1 to 400 | Bounded by 64k tokens / 32 MiB | 1 to 1,000 (keys `[A-Za-z0-9_-]{1,64}`) | Model-dependent (e.g. 200 on Luna, 1,000 on Gemini) | 1 to 128 |
| Refusal / safety representation | Per-question `type: "refusal"` (exit `3` in `AID.diff`) | No per-question refusal type | Request-level HTTP `400` safety code (`ErrSafetyBlocked`) | Preserves `type: "refusal"` when returned | Per-question `type: "refusal"` on `/v1/decisions` |
| Response `model` echo | Returned | Returned (resolved version, e.g. `jev-1.14.0`) | Omitted by API | Returned (resolved model ID) | Returned |

NVIDIA, SubQ, Celeris, and Fastino use the same named question and answer
maps as TypeSafe. AID accepts 2 to 255 choices. Each service can impose a
smaller request limit based on context length.

| Provider | Maximum questions | Maximum score levels | Details |
| --- | ---: | ---: | --- |
| NVIDIA | 512 | 255 | The adapter preserves optional predicate confidence. |
| SubQ | 256 | 10 | Question names have a 100-character limit. |
| Celeris | 512 | 64 | The request body can contain up to 100,000 JSON values and occupy up to 8 MiB. |
| Fastino | Context dependent | 255 | The adapter uses [`expected_level`](https://docs.fastino.ai/concepts/glide-score) for the weighted score. The `fastino/GLiDE` alias follows Fastino's serving version. |

The current implementation enforces three scope and verification boundaries:

- Multimodal inputs (images, audio, video, PDFs), conversation-item arrays, and experimental `box` questions are outside the current canonical v1 scope and return explicit `UnsupportedError` errors rather than dropping fields.
- Automated tests validate the adapters offline against documented wire schemas using `httptest`; live provider calls are gated behind `AID_LIVE_DECISIONS_TEST=1` and were not executed in automated builds.
- No automatic retries or cross-provider fallbacks occur; HTTP redirects are refused so credentials never cross host boundaries.

## Diff checks and exit codes

`--checks FILE` accepts a nonempty JSON object mapping check names to questions.
The default checks cover behavior changes, compatibility, and security-related
code. `tools/diff/examples/checks.json` shows alternate questions.

```sh
AID.diff --diff change.diff --checks tools/diff/examples/checks.json
AID.diff --staged --output text
AID.diff --example --json --timeout 60
```

Diff and context inputs are limited to 1 MiB each, checks files to 256 KiB, and
API responses to 4 MiB.

| Exit | Meaning |
| --- | --- |
| 0 | Preview or all requested answers received; no safety guarantee |
| 1 | File, Git, credential, network, safety-block, or API failure |
| 2 | Invalid arguments, config, checks, empty diff, or unsupported provider capability |
| 3 | At least one refusal; available answers still printed |

The standalone Python example remains at `tools/diff/python/assess_change.py`
for stdlib-only OpenAI `/v1/decisions` reference use and intentionally does not
load suite YAML.

## Discovery evidence

See [AID.discover](discover.md) for history-based tool discovery. It prepares
evidence without API credentials or model calls and keeps reusable snapshots in
the local private cache. The current agent applies criteria and obtains
independent review; discovery does not install tools or change guidance.

## Install agent skills and MCP

```sh
AID --init
AID --init --list
AID --init --provider codex --dry-run
AID --init --provider codex --provider claude
```

`AID --init` installs per-tool `SKILL.md` files and registers the `aid` stdio
MCP server (`AID --mcp`) for each selected client:

| Client | `--provider` ID | Skills directory | MCP configuration |
| --- | --- | --- | --- |
| Codex | `codex` | `~/.codex/skills` | `~/.codex/config.toml` (`[mcp_servers.aid]`) |
| Claude Code | `claude` | `~/.claude/skills` | `~/.claude.json` (`mcpServers.aid`) |
| Cursor | `cursor` | `~/.cursor/skills` | `~/.cursor/mcp.json` (`mcpServers.aid`) |
| Gemini CLI | `gemini` | `~/.gemini/skills` | `~/.gemini/settings.json` (`mcpServers.aid`) |
| Antigravity | `antigravity` | `~/.gemini/antigravity-cli/skills` | `~/.gemini/config/mcp_config.json` (`mcpServers.aid`) |
| OpenCode | `opencode` | `${XDG_CONFIG_HOME:-~/.config}/opencode/skills` | `${XDG_CONFIG_HOME:-~/.config}/opencode/opencode.json` (`mcp.aid`) |
| GitHub Copilot | `copilot` | `~/.copilot/skills` | `~/.copilot/mcp-config.json` (`mcpServers.aid`) |

The interactive picker supports arrows or j/k, Space to toggle, Enter to
review, u to update checked installed clients, and q/Esc to cancel. Installed
clients start checked; detected clients are displayed without preselection.
The review screen defaults to Cancel. Unchecking an installed client plans its
removal; u updates checked clients without removing unchecked ones.

Explicit `--provider` selections allow scripted setup. `--dry-run` prints a
plan without writing skills or client configuration. Only the selected clients
are modified, and shared MCP files keep all unrelated keys and foreign MCP
servers intact. No hooks or external plugins are required.

Installer state is tracked at `${XDG_STATE_HOME:-~/.local/state}/AID/installer.json`.
Owned hashes protect user edits on both skill files and the `aid` MCP entry;
conflicting unmanaged or edited entries block application. Files and parents
must avoid symlinks. Skill commands and MCP server registrations bind to
absolute sibling executables, so place the suite in its intended directory
before running initialization. After moving it, rerun `AID --init`.

## Update on the current device

The default release repository is `wallentx/AIDecisions-Toolkit`. Existing
configuration files are preserved; set `updates.repository` if yours is empty:

```sh
AID --update --check
AID --update --dry-run
AID --update
```

`--repo owner/repo` overrides configuration. A newer stable GitHub release
triggers a fresh tag checkout in a temporary directory, native builds, version
verification, and replacement of installed binaries. The user's source
checkout remains untouched. New tools are discovered from release manifests;
retired registered binaries are removed, while unrelated binaries are left
alone. Replacement failures trigger rollback.

Updates need Git, Go, network access, and a writable install directory. Windows
uses a temporary copied helper to replace executables after the launcher exits;
it reports the result-log path without claiming immediate completion. After
updating, rerun `AID --init` to refresh installed skills.

The updater has mock-server, build, and replacement tests. No live GitHub
release update has been performed. Native Windows builds and automated tests
run in CI; interactive Windows installation remains outside this device's
validation.
