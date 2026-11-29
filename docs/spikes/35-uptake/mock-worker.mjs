// Free scripted OpenAI-compatible endpoint for the #33/#35 uptake count: stops at once, changes nothing.
// usage: node mock-worker.mjs <port>   (no network beyond 127.0.0.1)
import http from 'node:http';
const port = Number(process.argv[2] || 0);
http.createServer((req, res) => {
  let b = ''; req.on('data', d => b += d); req.on('end', () => {
    res.setHeader('Content-Type', 'application/json');
    res.end(JSON.stringify({choices:[{index:0,message:{role:'assistant',content:'mock worker: no changes made'},finish_reason:'stop'}],usage:{prompt_tokens:50,completion_tokens:8}}));
  });
}).listen(port, '127.0.0.1', function () { console.log(this.address().port); });
