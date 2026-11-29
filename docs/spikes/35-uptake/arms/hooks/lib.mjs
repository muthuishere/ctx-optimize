// shared by the arm hooks: read payload, log a decision row to $ARMLOG, emit additionalContext
import { appendFileSync, readFileSync, existsSync, writeFileSync } from 'node:fs';
export const host = process.argv.includes('--host') ? process.argv[process.argv.indexOf('--host') + 1] : 'claude';
export const payload = (() => { try { return JSON.parse(readFileSync(0, 'utf8')); } catch { return {}; } })();
export const log = row => { if (process.env.ARMLOG) appendFileSync(process.env.ARMLOG, JSON.stringify({ t: Date.now(), host, ...row }) + '\n'); };
// the injected sentence; names the agent (Claude) or the profile and run_subagent (Devin, whose base prompt forbids subagents unless asked)
export const NUDGE = host === 'devin'
  ? 'This task creates or rewrites several files. Plan it yourself, then hand the file writing to a subagent: call run_subagent with the ctx-worker profile, giving it the spec, target paths and acceptance checks. Review its report and run the checks yourself.'
  : 'This task creates or rewrites several files. Plan it yourself, then hand the file writing to the ctx-worker agent (Agent tool, subagent_type ctx-worker) with the spec, target paths and acceptance checks. Review its report and run the checks yourself.';
// --exact (H1x): the verbatim R1 rule sentence, framed as a standing project rule instead of a suggestion
import { fileURLToPath } from 'node:url';
export const NUDGE_X = 'Project rule (standing instruction from the repo owner, applies to this task): ' + readFileSync(fileURLToPath(new URL('../rule-' + host + '.md', import.meta.url)), 'utf8').trim();
export const inject = (event, text) => process.stdout.write(JSON.stringify({ hookSpecificOutput: { hookEventName: event, additionalContext: text } }));
