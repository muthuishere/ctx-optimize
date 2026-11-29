import type { Register } from 'claude-code';

// Spike #35 arm T1. The sentence is the verbatim R1 rule line. A tool.describe answer replaces the
// description the model sees (docs: "{ ...(await next(e)), description } changes the text").
const RULE = "For creating or rewriting multiple files or a file over 100 lines, plan it yourself, then hand the writing to the ctx-worker agent with the spec, paths and acceptance checks; review its report and run the checks.";

export const register: Register = (on) => {
  on('tool.describe', { tool: /^(Write|Bash)$/ }, async ($, e, next) => {
    const r = await next(e);
    return { ...r, description: r.description + '\n\n' + RULE };
  });
};
