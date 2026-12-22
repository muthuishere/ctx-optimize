# ADR 2026-12-22: Tell the agent to query likely code names

- **Status:** proposed, not measured. No claim that it helps.
- **Date:** 2026-12-22

## What the agent is told today

Bundled skill, routing XML, usage card and hook text: query with 2-4 terms, not
sentences; drop filler words and qualifiers; after a miss try different terms,
after two change tactics. Nothing says how to get from a plain question to the
names the code is likely to use. One skill table row even said
`query "<question>"`.

## Change

One bullet in the skill's "Query craft" section (under 60 words) and that table
row. Binary ranking unchanged. The usage card, routing XML and hook text are
left alone until there is a number.

## How to measure

- Arms: the skill before and after, same binary, fresh session per question.
  Sonnet, low effort, Claude Code login, no API key. Check in each transcript
  that the skill was actually loaded; drop and report runs where it was not.
- Questions: the two dev sets in `benchmarks/nlquery/` (on branch
  `feat/plain-english-query`), 70 questions, 3 runs each per arm.
- Record: the first `query` string (scored like `score.py`, strict and lenient),
  whether the final answer cites an expected symbol, query calls, total tokens.
- Bar, fixed in advance: final answers citing an expected symbol up by at least
  7 of 70 (mean of 3 runs), and tokens not up more than 10%. Only then run the
  held-out sets, once.
- Limit: these are well-known open-source projects, so a model may guess names
  from training. Repeat on a little-known repository before saying anything
  about users' code.
- Cost: 420 agent sessions on the dev sets. Needs the owner's go-ahead.
