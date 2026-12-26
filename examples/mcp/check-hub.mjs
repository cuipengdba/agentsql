// Node.js 24. Redirect a UTF-8 JSON array to stdin. Never accept a filename,
// gateway URL, credentials or switches. Only fixed diagnostics go to stdout.
import { checkHubServices } from './hub.mjs';

const limit = 256 * 1024;
const fileResult = code => [{ index: 0, code }];

// JSON.parse keeps only the last value of a repeated key. Inspect the tokens
// of the already validated JSON as well, including escaped property names.
function repeatedKey(text) {
  const stack = [];
  for (const [token] of text.matchAll(/"(?:[^"\\]|\\.)*"\s*:?|[{}]/g)) {
    if (token === '{') stack.push(new Set());
    else if (token === '}') stack.pop();
    else if (token.endsWith(':')) {
      const name = JSON.parse(token.slice(0, -1));
      const keys = stack.at(-1);
      if (keys.has(name)) return true;
      keys.add(name);
    }
  }
  return false;
}

async function checkInput() {
  if (process.argv.length !== 2) return fileResult('format');
  const chunks = [];
  let bytes = 0;
  for await (const chunk of process.stdin) {
    bytes += chunk.length;
    if (bytes > limit) return fileResult('size');
    chunks.push(chunk);
  }
  const text = new TextDecoder('utf-8', { fatal: true }).decode(Buffer.concat(chunks));
  const services = JSON.parse(text);
  if (repeatedKey(text)) return fileResult('duplicate_field');
  return checkHubServices(services);
}

let issues;
try {
  issues = await checkInput();
} catch {
  issues = fileResult('format');
}
process.exitCode = !issues.length ? 0 : issues[0].index === 0 ? 2 : 1;
process.stdout.write(JSON.stringify(issues.length ? issues : fileResult('ok')) + '\n');
