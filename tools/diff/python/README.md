# Python example

`assess_change.py` preserves the importable, standard-library-only OpenAI
`/v1/decisions` reference example. Its CLI supports diff files, stdin, staged
changes, custom checks, request previews, and JSON output, reading
`OPENAI_API_KEY` from the environment.

Every caller must select an OpenAI Decisions model explicitly. The CLI requires
`--model MODEL`, and Python callers must pass `model=` to `build_request` or
`assess_change`. The example has no default model and does not read suite
configuration or model environment variables. Request previews also require a
model selection.

Use the native `AID.diff` executable for multi-provider Decisions support
(`openai`, `typesafe`, `gemini`, `openrouter`, and `litellm`),
`~/.config/AID/config.yml` configuration, isolated `api_key_file` settings,
automatic JSON output, and the installed agent skill workflow.

From the repository root:

```sh
python tools/diff/python/assess_change.py --model YOUR_DECISIONS_MODEL --example --dry-run
python -m unittest discover -s tools/diff/python/tests -v
```

Python callers can preview a request with
`build_request(diff, model="YOUR_DECISIONS_MODEL")` or make a request with
`assess_change(diff, model="YOUR_DECISIONS_MODEL")`. Replace the placeholder with
a Decisions model available to your OpenAI account.

Keep the example alongside the parent `checks.json` and `examples/` files,
which it loads relative to its own path.
