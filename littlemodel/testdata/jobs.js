// A tiny job queue in JavaScript, speaking littlemodel's JSON lines: the real
// thing in TestNodeJobQueue. JOBS_BUG=lost makes a crashed worker lose its job.
const readline = require('node:readline');

let waiting = '', running = '', done = '';

function apply(a) {
  if (a === 'take') {
    running = waiting[0];
    waiting = waiting.slice(1);
  } else if (a === 'finish') {
    done = [...done + running].sort().join('');
    running = '';
  } else if (a === 'crash') {
    if (process.env.JOBS_BUG !== 'lost') waiting += running;
    running = '';
  } else {
    waiting += a.slice('add '.length);
  }
}

readline.createInterface({ input: process.stdin, crlfDelay: Infinity }).on('line', (line) => {
  const q = JSON.parse(line);
  let reply = {};
  if (q.op === 'reset') ({ Waiting: waiting, Running: running, Done: done } = q.state);
  else if (q.op === 'apply') apply(q.action);
  else reply = { state: { Waiting: waiting, Running: running, Done: done } };
  process.stdout.write(JSON.stringify(reply) + '\n');
});
