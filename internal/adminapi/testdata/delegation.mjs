// Offline signature interoperability check for a disposable test credential.
import { createPublicKey, verify } from "node:crypto";
import { readFileSync } from "node:fs";
import assert from "node:assert/strict";
const [compact, kid, n, e] = readFileSync(0, "utf8").trim().split("\n");
const [header, body, sig] = compact.split(".");
const parse = part => JSON.parse(Buffer.from(part, "base64url"));
assert.deepEqual(parse(header), {alg:"RS256", kid, typ:"agentsql-delegation+jwt"});
const key = createPublicKey({format:"jwk", key:{kty:"RSA", n, e}});
assert(verify("RSA-SHA256", Buffer.from(header + "." + body), key, Buffer.from(sig, "base64url")));
const claims = parse(body);
assert.equal(claims.aud, "https://gateway.example.org/mcp");
assert.equal(claims.iss, "https://identity.example.org");
assert.equal(claims.agent_id, "agent-1");
assert(claims.exp > Date.now()/1000);
console.log("RS256_OK");
