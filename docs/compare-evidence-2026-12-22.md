# Evidence for the feature table on the compare page

Checked 2026-12-22 by reading a fresh shallow clone of each default branch. Nothing from those repos was run; hosted
docs sites were not read. One reading pass per tool (an agent each), with spot checks on the licences and on the
Graphify hook claim. "Not found" means searched and not confirmed. Paths are relative to each repo.

| tool | commit | date | version |
|---|---|---|---|
| Graphify | 2229fd5871a460d383406b889fe3ba1f7108a418 | 2026-12-20 | 0.9.132 (a v1.0.0 tag also exists) |
| CodeGraph | 6b9839fe13e62d8ea2836f49dbd043b0ef05b398 | 2026-12-12 | 1.6.7 |
| SpannerCG | 0be8aa41994daa80a3f2262bed4c6ff12dc4494b | 2026-12-21 | 0.1.19 |
| GitNexus | 38461ce7012764f602ee25328f0da6edfc85b024 | 2026-12-22 | v1.6.13-rc line |
| CodeGraphContext | 2148986db87ee15b8c718714d1ebd9251c4e73c2 | 2026-12-17 | 0.6.15 |

## Second check of compression, image shrink and delegation
Same day, a separate reader per tool was asked to disprove the first pass, searching the whole source for: truncate,
summarise, compact, compress, condense, trim, PostToolUse, updatedToolOutput, updatedMCPToolOutput,
additionalContext, tool.execute.after, afterShellExecution, AfterTool, resize, downscale, thumbnail, sharp, Pillow,
subagent, sub-agent, agents/, Task tool, delegate, model routing. Keyword search and targeted reads, not a full read.

| tool | output compression | image shrink | delegation |
|---|---|---|---|
| Graphify | not found (hooks only nudge or deny: hooks/hooks.json, graphify/cli.py:102,115) | not found (graphify/llm.py:890-907) | partly: subagents to build its own graph (graphify/skill.md:226, 280-282; skill-devin.md:5) |
| CodeGraph | not found (UserPromptSubmit only: src/installer/targets/claude.ts:443-487) | not found | not found |
| SpannerCG | not found (src/installer/targets/claude.ts:476) | not found | not found |
| GitNexus | not found (hooks only append: hooks/claude/claude-hook-runtime.cjs:333, hooks/opencode/gitnexus-plugin.js:555-560) | not found | partly: gitnexus/skills/gitnexus-review/ci-personas/*.md, SKILL.md:177, 184, 203 |
| CodeGraphContext | not found (own responses only: src/codegraphcontext/server.py:122-180) | not found | not found |

GitNexus upstream moved to 02afb0af during the check; that diff touches only package.json and a test tool.

## Limits on their own answers
None of these rewrites another tool's output, as far as we found.
- Graphify: graphify/terse.py:1 (compact query output)
- CodeGraph: src/mcp/tools.ts:467-530 (explore budget)
- SpannerCG: src/mcp/tools.ts:247-333 (explore budget)
- GitNexus: docs/mcp-reference.md:167 (maxTokens)
- CodeGraphContext: src/codegraphcontext/server.py:122 (response token limit)

## What was searched before writing "not found"
README, docs and source for: hooks, PreToolUse, PostToolUse, compress, truncate, resize, sharp, Pillow, agents/,
subagent, SCIP, LSP, embedding. GitNexus subagent use: gitnexus-claude-plugin/skills/gitnexus-review/SKILL.md:178, 201.

## Graphify
- Graph, skill, MCP: README.md:45, .claude-plugin/plugin.json
- Team: README.md:520, graphify/hooks.py:1021, graphify/serve.py:4294, README.md:367-374 (hosted MCP)
- SCIP: graphify/scip_ingest.py:4-7 says it is partial and not wired to the CLI
- Lookup: README.md:47 (no embeddings), graphify/serve.py:667
- Sources: graphify/pg_introspect.py:11, extractors/sql.py:550, detect.py:49-53, ingest.py:274
- Delegation: graphify/skill.md:282
- Read/search hooks: hooks/hooks.json, graphify/cli.py:95-130, README.md:289
- Hosts: README.md:252-289

## CodeGraph
- Graph, MCP, CLI: README.md:531, 551-560, src/mcp/tools.ts:2186
- Team: site/src/content/docs/reference/cli.md:45, README.md:55 (hosted product waitlist)
- SCIP: src/types.ts:248 declares it; no producer found
- Lookup: src/db/schema.sql:132, src/db/queries.ts:2414
- Sources: README.md:931, src/extraction/mybatis-extractor.ts:5
- Hooks: src/bin/codegraph.ts:1846 (UserPromptSubmit only)
- Hosts and runtime: README.md:406, 295, 833

## SpannerCG
- Graph, tools: src/mcp/tools.ts:596, 881, plugin/skills/spannercg/SKILL.md:26
- Team: README.md:3, terraform/README.md:75
- SCIP: README.md:425, src/extraction/scip-adapter.ts:878
- Lookup: src/db/schema.spanner.sql:79-83, src/mcp/tools.ts:2990
- Sources: src/extraction/grammars.ts:106-178
- Hooks: src/installer/index.ts:192-206, src/bin/codegraph.ts:2473-2486
- Hosts and runtime: src/installer/targets/types.ts:30, README.md:36, 370-379

## GitNexus
- Graph: README.md:28, 58-69
- Team: docs/cli-reference.md:30, README.md:166, docs/deployment.md:101
- SCIP/LSP: none found in gitnexus/src; type-resolution-system.md:99
- Lookup: gitnexus/README.md:249, 302, 467
- Sources: gitnexus/src/core/ingestion/pipeline-phases/markdown.ts, ipynb-extractor.ts, docs/cli-reference.md:109
- Hooks: gitnexus/src/cli/setup.ts:796, 812
- Deeper analysis: gitnexus/README.md:255-266
- Licence: LICENSE, README.md:195

## CodeGraphContext
- Graph: README.md:70
- Team: README.md:268, docs/docs/concepts/backends.md:13
- SCIP (off by default): README.md:256, src/codegraphcontext/cli/config_manager.py:114-115
- Lookup: src/codegraphcontext/viz/server.py:560, tool_definitions.py:57
- Sources: docs/docs/guides/datasource-indexing.md:29
- Hooks: src/codegraphcontext/cli/hook_manager.py:143 (git hooks only)
- Hosts: src/codegraphcontext/cli/setup_wizard.py:410

## Monorepo row (added 2026-12-25)
Read from the arena checkouts: SpannerCG `0be8aa4`, CodeGraph `572d22b`, Graphify `2fa6cd3`, GitNexus `91b2267`, CodeGraphContext `810ea8a` (older than the commits above except SpannerCG).
- SpannerCG: src/mcp/server-instructions.ts:58, 69 (`projectPath`); CodeGraph: src/mcp/server-instructions.ts:76, 95
- Graphify: README.md:385, graphify/dedup.py:313 (per subfolder, then `merge-graphs`)
- CodeGraphContext: src/codegraphcontext/server.py:203-221, tool_definitions.py:361
- GitNexus: repository groups (`group` commands in its CLI)
- SpannerCG entry types: src/types.ts:30-53 (`route` is there; nothing for environment variables, hosts or programs)

## Our column
openspec/changes/2026-12-22-host-parity/proposal.md (host table), CHANGELOG.md (the 0.22.0 entries).
