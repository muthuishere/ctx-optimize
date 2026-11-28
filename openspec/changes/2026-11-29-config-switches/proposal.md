# Config switches: on/off for compression, image shrink, delegation

Owner request 2026-11-29: "enable disable input compression and image compression and also output delegation and all".

## Problem
Compression and image shrink are on whenever their hooks are installed; delegation is on whenever the global model config names a worker. There is no switch short of uninstalling hooks or editing YAML.

## Decision
Four keys in `ctx-optimize config`, values `on|off` (input also accepts true/false/1/0/yes/no; output is always on|off):

| key | gates |
|---|---|
| `input_compression` | the post-tool hook compressing tool results (ADR 54) |
| `image_compression` | the pre-tool image shrink (ADR 55) |
| `output_delegation` | `delegate run` |
| `all` | master: effective(feature) = effective(all) AND effective(feature) |

- `config <key> on|off` writes global `~/ctxoptimize/config.json`; `--project` writes `.ctxoptimize/config.json`. Project wins over global; absent = on. Existing config files load and save byte-identically (new keys are omitempty strings placed after the existing ones).
- Resolution is per key: project value, else global value, else on. `all=off` anywhere in the winning chain for `all` turns every feature off; `config all on` never rewrites the feature keys.
- Off means: post-tool hook passes the result through untouched and records reason `disabled` in compress.ndjson; pre-tool hook does not rewrite the image path; `delegate run` exits non-zero with a one-line message naming the key, never dials; `delegate status` says it is switched off. Hooks stay installed; no settings file is touched. The explicit verbs (`compress`, `image shrink`, `read-lines`, `usage`) keep working.
- `config` (list) shows the four keys with effective value and source (default|global|project). `status` shows them. Every set is audited like other config keys.
- Hook cost: the switch is read from two small JSON files in-process (no extra process, no model); the project file is found by walking up from the hook payload's cwd.

## Tests
Per key off blocks only its feature; all=off blocks the three; project overrides global both ways; absent = on; byte-identical Save of an old config; hook passthrough reason recorded; delegate run refuses without dialing.
