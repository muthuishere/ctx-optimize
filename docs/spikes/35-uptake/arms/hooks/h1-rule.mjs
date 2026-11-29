// H1: deterministic rule on the user prompt. Match -> inject NUDGE naming the agent; no match -> inject nothing.
import { payload, log, inject, NUDGE, NUDGE_X } from './lib.mjs';
export const decide = p => {
  const verb = /\b(create|scaffold|generate|port|implement|migrate|write|build|document|rewrite)\b/i.test(p);
  const multi = /\b(\d+|several|multiple|all|each|every|four|five|six|seven|eight|nine|ten)\s+(\w+\s+){0,2}(files?|entities|modules?|handlers?|tests?|docs?|operations?|functions?)\b|\bat least \d+ (test )?files\b|\b(\d{3})[- ]lines?\b|\bat least \d{3} lines\b|\bsplit(ting)? it over\b|\bone (source )?file per\b|\btable-driven tests\b|\bdocs?\/|\bevery exported\b/i.test(p);
  return verb && multi;
};
if (import.meta.url === 'file://' + process.argv[1]) {
  const p = payload.prompt || payload.user_prompt || '';
  const hit = decide(p); log({ hook: 'h1', decision: hit, prompt_chars: p.length });
  if (hit) inject('UserPromptSubmit', process.argv.includes('--exact') ? NUDGE_X : NUDGE);
}
