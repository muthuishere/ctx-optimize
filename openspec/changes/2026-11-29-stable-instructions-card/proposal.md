# Stable instructions card: same version never rewrites, NONE never writes, opt-out (#19)

Status: proposed (coordinator brief, 2026-11-29). Fixes GitHub issue #19. Template wording is NOT changed here.

## Problem

`.ctxoptimize/instructions.md` is documented as refreshed UPGRADE-ONLY with user text outside the
markers untouched (CLAUDE.md, `internal/project/instructions.go`). Issue #19 (0.15.4): `up` rewrites the
card on every run, `up --instructions NONE` still rewrites it, and a team that edited the committed card
(em-dashes to colons for a CI house-style rule) has the edit undone by the next `up`.

## Measured on HEAD (2da37dd, hermetic tests in `internal/app/instructions_card_test.go`)

| scenario | result on HEAD |
|---|---|
| same version, pristine card | byte-identical, no write (the `out == s` short-circuit) |
| same version, text OUTSIDE the markers edited | outside text preserved; block compared to template, equal, no write |
| same version, text INSIDE the markers edited (72 em-dashes on 56 lines of the 19,964-byte template replaced by ":") | **block rewritten from the template**: the edit is lost. Only bytes between the begin marker and the end marker change; outside bytes stay identical |
| `up --instructions NONE`, card edited inside | **rewritten**: `cmdUp` never reads the flag |
| `up --instructions NONE`, existing config, no card | **created** |
| `"instructions": false` in config.json | `up` exits 1: `cannot unmarshal bool into Go struct field Config.instructions of type string` |

So the code is upgrade-only in the version sense, but `ensureInstructions` only refused a NEWER file stamp.
Equal version fell through to "rewrite the block if it differs from the template", which is exactly what any
in-block edit looks like. A dev build whose describe string differs but parses to the same x.y.z (`0.15.4-3-gabc`)
hit the same path.

## Decision

1. Rewrite the managed block only when the running binary is **strictly newer** than the stamp in the begin
   marker. Equal or older stamp: no read-modify-write at all, file byte-identical. (A template change shipped
   without a version bump is not picked up by an already-stamped file; releases bump the version, and a hash
   in the marker to detect it would be new machinery for no demonstrated need.)
2. `up` skips the card when the EFFECTIVE instructions choice is NONE, resolved as init resolves the pointer
   choice: `--instructions` flag, else project config, else global setting (case-insensitive, `.md` tolerated).
   Other values do not affect the card. `up` does not persist the flag (init does, unchanged).
3. `"instructions": false` in `.ctxoptimize/config.json` is the team opt-out: `EnsureInstructions` neither
   creates nor upgrades the card (also covers init/Scaffold). The key already carries the pointer-file string
   (CLAUDE|AGENTS|ALL|NONE), so the field becomes its own type `InstructionsChoice` with its own
   (Un)MarshalJSON (string or `false`; `true` = default). It is NOT a whole-Config marshaller: that moved the
   key to the end of config.json (a noise diff on every team's next Save). The key keeps its struct position;
   `TestConfigSaveKeyOrderAndStability` pins order and Load+Save byte-identity.

Out of scope, noted (gap): `init --instructions NONE` and the `up` bootstrap lane still scaffold the card on a
fresh repo (use `"instructions": false` there).

Dev builds (`vX-N-gsha`) are never strictly newer than the same base version, so a template change reaches
existing cards only at a version bump.

## The issue's second ask (not done): drop em-dashes from the template

Not changed, per brief. It would touch `internal/project/templates/instructions.md` (72 U+2014 on 56 lines),
and the em-dashes in the other scaffold templates (`pull.js.sample`, `push.js.sample`, `example.js.sample`,
`remote.example.md`, `resolutions.json.sample`), the pointer block text in `internal/project/project.go`,
and tests that match template phrases. It needs a version bump to reach existing cards (decision 1), and a
wording decision from the owner.

## Tests (stdlib, `t.TempDir` + `CTX_OPTIMIZE_STORE`)

- `TestEnsureInstructionsSameVersionKeepsEditedBlock`: edited block, same version, byte-identical.
- `TestEnsureInstructionsOptOutFalse`: no create, no upgrade.
- `TestConfigInstructionsFalseRoundTrip`: false survives Load/Save; string form intact.
- `TestUpLeavesEditedCardAlone`, `TestUpInstructionsNoneNeverCreatesCard`, `TestUpHonoursInstructionsFalseInConfig`.
- Existing upgrade, preserve-user-text, never-downgrade and removed-block tests unchanged and green.
