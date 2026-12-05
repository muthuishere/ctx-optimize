# ADR 56 (DRAFT): our own OS OCR for images the model reads, done the way aos does it

Status: ACCEPTED 2026-12-03 (owner: "cool so we are good to start"; WSL must use Windows OCR). Earlier: DRAFT, waiting for the owner's yes. Owner direction 2026-11-28: "no need aos, we need to build similar like how aos reads" (operating-system OCR, no tesseract, no aos dependency).

## FINAL SPEC (2026-12-03): this section wins over everything below it, which is history
1. **Engine.** Import `github.com/muthuishere/aos/ocr` v0.21.0 as a Go library. Rejected: exec'ing the OS commands, pinning v0.20.0, and requiring aos on macOS/Windows.
   - Measured: CGO_ENABLED=0 builds work on darwin/windows/linux; +214 KB to the main binary; no start-up cost (`ctx-optimize version` x20: 85.2 ms without the import vs 75.7 ms with it, i.e. noise).
   - Every release target (incl. linux/arm64, windows/arm64) must build in `task ci`.
2. **Keys** (global + project, like the rest of compress.*). `compress.image_ocr` is dropped; `image_mode` replaces it.
   - `compress.image_mode = off | shrink | ocr`. Default: shrink when image compression is on. ocr stays OPT-IN until the 20-screenshot A/B.
   - `compress.image_ocr_engine = auto | os | command`. auto = OS (macOS, Windows, **WSL → Windows OCR**), else command, else shrink.
   - `compress.image_ocr_command` (template, {{file}} passed as one argv element, no shell)
   - `compress.image_ocr_format = text | json | tesseract-tsv`
   - `compress.image_ocr_timeout_ms` (default 5000)
   - `compress.image_variants = 25,50` (+ recommended + full)
   - `compress.image_small_floor = 25`
   - `compress.image_gray = ` (empty = none)
3. **Card.** A template (embedded default per host: claude, devin) that the user can override at `<store-root>/image-card.md` and `.ctxoptimize/image-card.md`.
   - Placeholders: {{path}} {{dims}} {{bytes}} {{engine}} {{ocr_text}} {{variants}} {{recommended}}. An unknown placeholder fails at config time.
   - The default says that the OCR is the complete text, and to read a copy only for colours/layout or when exact characters matter.
   - OCR words/lines smaller than ~8 px or below confidence (when the engine gives one) are dropped (ocrs/tesseract read shapes as letters).
4. **Variants.** All of them are files in `<store-root>/artifacts/images/`, **including full** (a copy of the original; a hard link where possible).
   - The hook passes through any read inside that folder.
   - **The card never lists the original's own path**: reading it would redirect to the card again (the loop seen in the Windows run: two card reads in a row).
   - Recommended = smallest scale where min OCR line height ≥ 14 px, clamped to [floor, 100], rounded to multiples of 28 px, merged with an equal menu entry.
5. **WSL (owner, 2026-12-03: "wsl must use Windows OCR").** The aos/ocr package detects WSL and runs aos.exe ≥ v0.20.0 through interop.
   - A missing or too-old aos.exe (no `ocr` command) → `ocr-check` names the problem and the install line for Windows; the hook falls back to shrink.
   - `install-ocr.sh` on WSL installs nothing and points at ocr-check (`OCR_FORCE_TESSERACT=1` overrides).
   - NOT YET VERIFIED on a real WSL: the only Windows PC (muthukumara7b6b) has no WSL installed, and the aos.exe on it are 0.5.0/0.17.0, both without ocr.
6. **Linux.** tesseract through `scripts/install-ocr.sh` (sets command + format, then runs ocr-check).
7. **New verbs.**
   - `ctx-optimize image card <file>` prints the rendered card
   - `ctx-optimize config input-compress image ocr-check` runs the engine on an embedded sample, then prints engine, ms, text and any problem
8. **Logging.** One compress.ndjson line per image: mode, engine, ms, OCR lines, recommended %, card size. A later read of a variant is logged with its %.
9. **Done means:**
   - `task ci` green, `task golden` untouched
   - a real-host e2e (Claude haiku + Devin free) in klark session **ctx-optimize0test**: code question answered from the card, colour question answered from a variant, a "full" request reaching full resolution without a loop
   - the Windows Claude run through agentbus
   - WSL once one exists

## Implementation notes (2026-12-03, built on feat/image-ocr): deviations from the final spec
- **`image_ocr_command` is machine-only.** A repo's `.ctxoptimize/config.json` is ignored for it (and `--project` refuses it): a cloned repo must never choose a program the hook runs automatically. Every other image key takes `--project`.
- **The full copy is a COPY, never a hard link.** A link shares the user's inode: reusing it refreshes its mtime (changing the user's file) and the age-based prune judges it by the user's old mtime and could remove it before it is read. Tests pin both.
- **`{{path}}` renders the file NAME only**, never a readable path (rule 4: no loop). The default templates for both hosts are tested for the original's absolute path.
- **Card mode applies to `Read`/`read` only.** `view_image`-style tools cannot open a text card, so they keep getting the shrunk copy (logged as fallback `tool-not-text`).
- **No text threshold.** Zero lines left after the small-text/confidence filter falls back to shrink (`ocr-no-text`); any threshold is the A/B's to set.
- **Auto engine:** on a platform with an OS engine, a configured command is tried only when the OS engine reports ErrUnsupported (e.g. a WSL with no usable aos.exe).
- **Claude's default card is text-first (2026-12-04).** The product e2e showed Claude haiku reading the 25% copy on the pure-text question every time: the card said "or when exact characters matter (OCR can misread)" and "Recommended: the 25% copy (~170 tokens)", both invitations to verify. The Claude template is back to the spike's wording ("read ONE of these only if the text above is not enough (colours, layout, shapes)") and its prose no longer names a recommended copy (the menu still marks the entry "(recommended)"). Measured with the e2e runner's `CARD_TEMPLATE_FILE` knob, Claude haiku, code question, 3 runs each: spike wording + the Recommended sentence read the 25% copy; the same wording without that sentence read no pixels at all (3/3, nothing stored), and 3/3 again in the full product matrix. This supersedes the "keep the read a copy if exact characters matter line" note under the Linux installer table for Claude; Devin's template keeps it. The no-loop note moved from the template prose to the full-resolution menu entry ("reading the original file again only returns this card").
- **Devin's card rows = 2 on the full case is a parallel duplicate, not a loop (2026-12-04).** Devin's session db shows ONE assistant turn with two tool calls on the same path: `read(file_path)` and `read(file_path, image_size: "full")`, fired together (the hook events carry the same millisecond). Both got the card; the model never re-read it, so the "reading the original again returns the card" sentence could not have prevented it. A pass-through for `image_size: "full"` was built and REVERTED: in a later run Devin set `image_size: "full"` on its very first read of a plain "reply with the code" question, and the pass-through then served ~1,296 tokens of pixels instead of a ~270-token card. The hook cannot tell a user's full request from the model's whim, and the duplicate card costs one extra ~270-token read, so the product stays as is. The e2e assertion counts card rows inside one 2-second burst as one turn (shown as "2 (parallel)"); a later second card is still a FAIL (the loop).
- **Runner: two harness flakes, both fixed (2026-12-04).** The Devin cases that "never ran" (0 rows, no hook event, 4x `agent_not_found`) were (a) `klark agent start` answering `agent_pane_busy` while a fresh pane's shell was coming up, output discarded by the runner, and (b) `agent_name_taken`: the runner named every Devin agent "a" and another test run in the same klark session already held it. `e2e/images/run.sh` now retries the start, names each agent uniquely, retries a case that still never ran up to 3 times and reports it as HARNESS, never FAIL. `REPEAT=n` runs every case n times.
- Template validation happens when `image-mode ocr` is set, in `ocr-check` and in `image card`; in the hook a bad template falls back to shrink (`card-template`).

## How aos does it (read from source, ~/muthu/gitworkspace/aos)
- macOS: internal/engine/adapter/darwin/ocr.go. Uses cgo and the objc runtime: VNImageRequestHandler plus VNRecognizeTextRequest (accurate, language correction), lines and words with boxes. It OCRs a screen capture (CGWindowListCreateImage); for us the input is a CGImage from a FILE instead.
- Windows: internal/engine/adapter/windows/find.go. Pure Go WinRT COM against Windows.Media.Ocr.OcrEngine (in-box since Windows 10). No cgo.
- Linux: no OS OCR.

## Can we import aos's code directly? (checked 2026-11-28)
No, not as it is:
- every OCR file is under `internal/` (internal/engine/adapter/{darwin,windows,linux}), and Go refuses to import another module's internal packages
- aos exposes no public package (only cmd/ and internal/)
- the darwin path is cgo, which our CGO_ENABLED=0 builds can't link

If aos moved OCR into a public package (for example `github.com/muthuishere/aos/ocr` taking an image file), we could import the Windows part directly. The macOS part would still need cgo, unless that package were rewritten on purego, which would help aos too.

## The constraint
Both ctx-optimize binaries are built with CGO_ENABLED=0 (.goreleaser.yml lines 12 and 34) for cross-compiling. So aos's darwin cgo path can't be copied as is.

## Options for macOS
A. **purego (owner: purego only, 2026-11-28)** (github.com/ebitengine/purego): calls objc_msgSend and loads Vision.framework without cgo. Keeps CGO_ENABLED=0 and cross-compile. Adds one dependency (pure Go, widely used: ebitengine). Recommended.
B. A cgo darwin build of the companion only, on a macOS release runner. Breaks the single cross-compile pipeline.
C. Shell out to a tiny Swift script via /usr/bin/swift. Slow (seconds), needs Xcode CLT. Rejected.

## Decision (proposed, revised 2026-11-28: owner said "os commands directly")
0. **Released 2026-11-28: github.com/muthuishere/aos/ocr v0.19.0, then v0.20.0 with `aos ocr <image> --json` and the WSL hop (aos ADR 0004). Pin v0.20.0. The WSL path is unit-tested only; there is no real WSL end-to-end run yet.** (aos ADR 0003). No cgo, verified with CGO_ENABLED=0 on macOS arm64/amd64 and live on Windows amd64. Limits: Confidence is 0 on Windows; WebP must be decoded by the caller; Windows needs an OCR language installed; Go 1.26+.
   **OCR comes from aos's public package as a dependency** (owner, 2026-11-28, final): `github.com/muthuishere/aos/ocr`, **purego only**, with no cgo and no shell-out. Reasons:
   - `osascript` and `powershell` can be blocked by policy, and aos's own history shows Windows Defender quarantined aos.exe after it started a hidden PowerShell. That is why aos bans PowerShell.
   - aos's macOS OCR today is cgo (19 files, darwin built with CGO_ENABLED=1), so it needs a purego port (objc_msgSend plus Vision.framework). Windows reuses aos's pure-Go WinRT code. Linux returns ErrUnsupported.
   - The osascript JXA test (both lines read exactly, about 480 ms) stays here as proof that Vision reads such text; it is not the shipping path.
1. OCR is run by the main binary itself, as an exec of the OS command above (user-machine only, no network, deterministic for the same OS version). This is the same kind of OS call as opening a file. It is not an LLM.
2. Images the model reads (ADR 55 PreToolUse): when compress.image_ocr is on (opt-in, default off until the A/B), OCR the image:
   - Text-heavy (OCR covers enough of the image, threshold set by the A/B): the read is pointed at a TEXT file in the artifacts folder holding a small thumbnail path, the OCR text in reading order, and the full image path to read if detail is needed. Exact routing to be decided by the spike (a text file read, or a mod's context).
   - Otherwise: today's 1024 px copy.
3. Never blocks, and any failure falls back to ADR 55's behaviour. The result is cached by image sha.
4. Spike first: does the hook's text file reach the model? Then an A/B on 20 real screenshots (terminal, IDE, browser, error dialog, diagram, photo): task answers correct with the image vs the thumbnail plus OCR, and tokens per turn. Real-host runs only in ctx-optimize0test.

## WSL (owner, 2026-11-28; design from aos's recommendation)
On WSL, OCR uses WINDOWS OCR. The hop lives inside aos's ocr package, so every consumer gets it:
- aos gains `aos ocr <image> --json` (same Line/Word shape).
- On Linux, if WSL is detected (/proc/sys/fs/binfmt_misc/WSLInterop or WSL_DISTRO_NAME), the package finds aos.exe (cached path, %LOCALAPPDATA%\aos, %LOCALAPPDATA%\Programs\aos, PATH), converts the path with wslpath -w, and runs aos.exe through interop. RecognizeImage writes a temp PNG first.
- No aos.exe: a clear error ("install aos on Windows"), wrapping ErrUnsupported. ctx-optimize then falls back to the shrunk image.
- Options.NoWSLHop for callers that must never start a process.
- No bundled Windows helper: it would add MBs and drop an unsigned exe in %TEMP%, the pattern Defender flagged.
- Cost: one process start (about 100-200 ms) per image on WSL. Works on WSL1 and WSL2, including files inside the distro (\\wsl$ path).
- Consequence for ctx-optimize: on WSL, OCR needs aos installed on the Windows side. Without it, behaviour is exactly today's.

## Card + variant menu (owner direction 2026-12-03; DRAFT, spike first)
The model gets OCR text FIRST and chooses the pixels itself. Owner: "ocr is first if windows or mac; if they want they will reduce and take".

1. **Modes.** `compress.image_mode = off | shrink | ocr`.
   - `shrink` = ADR 55 today.
   - `ocr` = the card below. It falls back to `shrink` when OCR is unavailable (Linux without aos.exe), fails, or finds too little text (photo or diagram; threshold from the A/B).
2. **The card.** The PreToolUse hook points the read at a text file in `<store-root>/artifacts/images/<sha>.card.md` holding:
   - the original's path, dims, size, and the OCR engine
   - the OCR text in reading order
   - a menu of variants, each with its percentage of the original, dims, grayscale or not, an estimated token cost (ceil(w/28) x ceil(h/28)) and a path
   - the line "read one of these only if the text above is not enough"
3. **Variants as percentages, calculated automatically.**
   - The menu is a percentage list, `compress.image_variants = 25,50,100`. 100 = the original (capped by the host's own limit).
   - The binary also adds one **recommended** variant. It is the smallest scale at which the smallest OCR line is still about 14 px tall: `scale = clamp(14 / min_line_h, small%, 100%)`, rounded up to a multiple of 28 px so no token is wasted on a partial tile.
   - So a 4K terminal shot with 30 px text gets about a 47% copy, not a fixed 1024.
   - Grayscale is optional per variant (`compress.image_gray = 25`). It reduces bytes only, NOT tokens, because tokens depend on pixel count. That is why it is never presented as a token saving.
   - Variants are made at card time and cached by sha. Resizing takes milliseconds, and making them up front avoids a second hook round trip.
4. **The card prompt is configurable.** The card's text is a template:
   - an embedded default, overridable at `<store-root>/image-card.md` (global) and `.ctxoptimize/image-card.md` (project)
   - placeholders: `{{path}} {{dims}} {{bytes}} {{engine}} {{ocr_text}} {{variants}} {{recommended}}`
   - an unknown placeholder fails loudly at `config` time, not in the hook
   - `ctx-optimize image card <file>` prints the rendered card (the shared primitive, as `image shrink` is for ADR 55)
5. **No loop.** Any read of a path inside `<store-root>/artifacts/images/` passes through the hook untouched.
6. **The decision is recorded.** Every image read appends one line to compress.ndjson with: mode, OCR line count and coverage, the recommended %, the variant the model later read (if any), and tokens saved compared with the original. This tells the A/B which percentages the model actually picks.

7. **Linux (and any OS): your own OCR command** (owner, 2026-12-03). This follows the remote = YOUR script doctrine: the binary bundles no engine.
   - `compress.image_ocr_engine = auto | os | command | off`.
     - `auto`: the OS engine where there is one (macOS, Windows, WSL with aos.exe), otherwise the command if one is set, otherwise shrink.
     - `command`: the command even on macOS or Windows, for people who prefer tesseract or a GPU engine.
   - `compress.image_ocr_command = "tesseract {{file}} - tsv"`, a template. The path is passed as one argument and never through a shell (the same rule as the bridge argv).
   - `compress.image_ocr_format = text | json | tesseract-tsv`:
     - `text`: one line per line of text, with no boxes, so the recommended size uses the default scale.
     - `json`: the aos Line shape `[{text,x,y,w,h}]`.
     - `tesseract-tsv`: parsed natively, so tesseract needs no wrapper script.
   - A timeout of `compress.image_ocr_timeout_ms` (default 5000). A non-zero exit, a timeout or empty output falls back to shrink and is logged in compress.ndjson, never shown to the model.
   - `ctx-optimize config input-compress image ocr-check` runs the configured engine on a built-in sample image and prints the engine, the time taken and the text. It's the one-line way to see whether OCR works on this machine.
   - Measured 2026-12-03, tesseract 5.5.2 on the Mac, the test image: "IMG-4242" read exactly in 275 ms, and the TSV has line boxes (height 112 px), so the recommended-size calculation works. Linux itself is not run yet.
   - **Nothing is bundled; we give install instructions** (owner, 2026-12-03: most Linux use is headless, and it must be fast and small, not a huge tesseract). Measured in Docker on linux/arm64 against the same 1920x1080 test image, warm runs:

     | engine | install | footprint | time | text | boxes |
     |---|---|---|---|---|---|
     | **ocrs 0.14.0** (Rust, robertknight/ocrs) | `cargo install ocrs-cli` | one 10.5 MB binary + 12 MB models (downloaded once on first run to ~/.cache/ocrs) | 60-122 ms | IMG-4242 exact, plus a false "T"/"E" read from the circle | yes (`--json`, line vertices) |
     | tesseract 5.5.0 | `apt install --no-install-recommends tesseract-ocr` | 71 apt packages; eng data 15 MB | 103-145 ms | IMG-4242 exact | yes (tsv) |
     | RapidOCR (onnxruntime) | pip | onnxruntime + opencv; failed on slim Debian (libxcb missing) | - | - | - |

   - **Owner decision 2026-12-03: tesseract is the Linux engine, installed by one shell script** (below). ocrs stays a documented option. ~~Recommendation: ocrs is the documented default~~ for Linux: one self-contained binary and the fastest. Tesseract is the alternative for anyone who already has it. RapidOCR is rejected, because it's heavy and needs GUI libraries on a headless box.
   - Formats become `text | json | ocrs-json | tesseract-tsv`, and `ocr-check` prints the ocrs install line when no engine is found.
   - Open questions:
     - ocrs's false reads on non-text shapes need a confidence or size filter before the card shows them.
     - Whether ocrs publishes prebuilt Linux binaries (so cargo isn't needed) is not checked yet.

8. **Linux install: `scripts/install-ocr.sh`, one POSIX sh script** (owner, 2026-12-03). It is opt-in and the user runs it; the binary never runs it.
   - Instruction: `curl -fsSL https://raw.githubusercontent.com/muthuishere/ctx-optimize/main/scripts/install-ocr.sh | sh`. `ocr-check` prints this line when no engine is found.
   - What it does:
     - detects apt, dnf, yum, apk, pacman or zypper and installs tesseract plus English only (`--no-install-recommends` on apt); `OCR_LANGS="eng deu"` adds more languages
     - uses sudo only for the package install
     - checks the languages are present
     - if ctx-optimize is installed, sets `ocr-engine command` and runs `ocr-check`
   - Exits 0 doing nothing on macOS. Notes Windows OCR on WSL.
   - It is a doc-level helper, not product code, so the "no shell scripts in the user path" rule for grammar builds doesn't apply. Raise it if you disagree.
   - Tested 2026-12-03 in Docker (linux/arm64), each container installing and then OCRing the test image:

     | distro | manager | tesseract | read |
     |---|---|---|---|
     | debian stable-slim | apt | 5.5.0 | IMG-4242 |
     | ubuntu 24.04 | apt | 5.3.4 | IMG-4242 |
     | fedora 41 | dnf | 5.4.1 | IMG-4242 |
     | opensuse leap 15.6 | zypper | 5.5.0 | IMG-4242 |
     | alpine 3.20 | apk | 5.3.4 | **IMGG-4242** (misread: an older tesseract and model) |
     | arch | pacman | - | not verified: the arch image is amd64-only and pacman's sandbox fails under emulation on this Mac (a Docker limit, not the script) |

   - The alpine misread is a reminder that OCR text can be wrong. The card should keep the "read a copy if exact characters matter" line.

### Spike before any product code (owner, 2026-12-03)
In e2e/images, technique `pre_card`, klark session ctx-optimize0test, Claude haiku and Devin free:
- (a) Does the card text reach the model (it answers the OCR'd code without seeing pixels)?
- (b) For a visual question (the colour of a shape), does the model read a menu variant itself, and does that read pass through?
Result: spike-ocr-card.md in this folder.

## Open questions for the owner
2. Opt-in until the A/B proves it, then default on for text-heavy images?
