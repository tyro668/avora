# agy stream-json samples

The doc-derived examples use the [AGY headless protocol documentation](https://antigravity.google/docs/cli/headless/).
During replay the fake CLI replaces `/home/user/project` with its private workspace.

| File | Source |
|---|---|
| `doc-stream.jsonl` | Verbatim "Streaming JSON" example. Its `init` names no agent, so Avora refuses it. |
| `composed-stream.jsonl` | The same example, `init` with `agent` and `model` as documented for `--agent`/`--model`. |
| `composed-chunks.jsonl` | The first turn of the stdin example (ACTIVE delta, then DONE), under the composed `init`. |
| `composed-tool.jsonl` | The composed `init` plus the documented `run_command` tool step. |
| `recorded-structured-finish.jsonl` | A real `gemini-4-hydrogen-high` turn with a synthetic client tool. Session ID, cwd and intermediate text are normalized. The standalone `finish` step precedes the successful result containing the tool call. |
