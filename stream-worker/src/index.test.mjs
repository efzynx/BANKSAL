import test from "node:test";
import assert from "node:assert/strict";
import worker from "./index.mjs";

const SECRET = "test-worker-secret-0123456789abcdef";
const enc = new TextEncoder();

async function sign(secret, key, tid, uid, exp, max) {
  const k = await crypto.subtle.importKey(
    "raw",
    enc.encode(secret),
    { name: "HMAC", hash: "SHA-256" },
    false,
    ["sign"],
  );
  const sig = await crypto.subtle.sign(
    "HMAC",
    k,
    enc.encode(`${key}\n${tid}\n${uid}\n${exp}\n${max}`),
  );
  return [...new Uint8Array(sig)].map((b) => b.toString(16).padStart(2, "0")).join("");
}

function makeEnv(objects, extra = {}) {
  const r2 = {
    async head(key) {
      const buf = objects[key];
      if (!buf) return null;
      return { size: buf.byteLength, httpMetadata: { contentType: "audio/flac" } };
    },
    async get(key, opts) {
      const buf = objects[key];
      if (!buf) return null;
      const size = buf.byteLength;
      const r = opts?.range;
      let offset = 0;
      let length = size;
      if (r?.suffix != null) {
        length = Math.min(r.suffix, size);
        offset = size - length;
      } else if (r?.offset != null) {
        offset = r.offset;
        length = Math.max(0, Math.min(r.length ?? size - offset, size - offset));
      }
      const slice = buf.slice(offset, offset + length);
      return {
        size,
        range: { offset, length },
        httpMetadata: { contentType: "audio/flac" },
        body: new ReadableStream({
          start(controller) {
            controller.enqueue(slice);
            controller.close();
          },
        }),
      };
    },
  };
  return {
    R2: r2,
    BANKSAL_STREAM_WORKER_SECRET: SECRET,
    ALLOWED_ORIGINS: "https://banksal.my.id",
    MAX_CHUNK_BYTES: String(512 * 1024),
    NOW_MS: 1_800_000_000_000,
    ...extra,
  };
}

async function signedUrl(key, tid = "tr-1", uid = "42", exp = 1_800_000_900, max = 512 * 1024) {
  const sig = await sign(SECRET, key, tid, uid, exp, max);
  const u = new URL("https://stream.banksal.my.id/stream");
  u.searchParams.set("key", key);
  u.searchParams.set("tid", tid);
  u.searchParams.set("uid", uid);
  u.searchParams.set("exp", String(exp));
  u.searchParams.set("max", String(max));
  u.searchParams.set("sig", sig);
  return u;
}

test("clamps open-ended Range requests to max chunk and sets private no-store", async () => {
  const data = new Uint8Array(1024 * 1024);
  data.fill(7);
  const env = makeEnv({ "global/track.flac": data });
  const u = await signedUrl("global/track.flac");
  const resp = await worker.fetch(
    new Request(u, {
      headers: {
        Range: "bytes=0-",
        Origin: "https://banksal.my.id",
      },
    }),
    env,
  );
  assert.equal(resp.status, 206);
  assert.equal(resp.headers.get("Content-Range"), `bytes 0-${512 * 1024 - 1}/${data.byteLength}`);
  assert.equal(resp.headers.get("Content-Length"), String(512 * 1024));
  assert.equal(resp.headers.get("Cache-Control"), "private, no-store");
  assert.equal(resp.headers.get("Access-Control-Allow-Origin"), "https://banksal.my.id");
  const body = new Uint8Array(await resp.arrayBuffer());
  assert.equal(body.byteLength, 512 * 1024);
});

test("rejects missing Range, download=1, expired URL, tampered key, and traversal", async () => {
  const data = new Uint8Array(4096);
  const env = makeEnv({ "global/track.flac": data });

  const u = await signedUrl("global/track.flac");
  assert.equal((await worker.fetch(new Request(u), env)).status, 403);

  const dl = new URL(u);
  dl.searchParams.set("download", "1");
  assert.equal(
    (await worker.fetch(new Request(dl, { headers: { Range: "bytes=0-99" } }), env)).status,
    403,
  );

  const badKey = new URL(u);
  badKey.searchParams.set("key", "vault/2/private.flac");
  assert.equal(
    (await worker.fetch(new Request(badKey, { headers: { Range: "bytes=0-99" } }), env)).status,
    403,
  );

  const expired = await signedUrl("global/track.flac", "tr-1", "42", 1_799_999_999);
  assert.equal(
    (await worker.fetch(new Request(expired, { headers: { Range: "bytes=0-99" } }), env)).status,
    403,
  );

  const trav = await signedUrl("global/../vault/2/private.flac");
  assert.equal(
    (await worker.fetch(new Request(trav, { headers: { Range: "bytes=0-99" } }), env)).status,
    403,
  );
});

test("supports HEAD, suffix ranges, and returns 416 beyond EOF", async () => {
  const data = new Uint8Array(1024);
  for (let i = 0; i < data.length; i++) data[i] = i % 256;
  const env = makeEnv({ "global/a.flac": data });
  const u = await signedUrl("global/a.flac");

  const head = await worker.fetch(new Request(u, { method: "HEAD" }), env);
  assert.equal(head.status, 200);
  assert.equal(head.headers.get("Content-Length"), "1024");

  const suffix = await worker.fetch(
    new Request(u, { headers: { Range: "bytes=-4" } }),
    env,
  );
  assert.equal(suffix.status, 206);
  assert.equal(suffix.headers.get("Content-Range"), "bytes 1020-1023/1024");
  assert.deepEqual([...new Uint8Array(await suffix.arrayBuffer())], [252, 253, 254, 255]);

  const oob = await worker.fetch(
    new Request(u, { headers: { Range: "bytes=5000-6000" } }),
    env,
  );
  assert.equal(oob.status, 416);
  assert.equal(oob.headers.get("Content-Range"), "bytes */1024");

  const throwingEnv = makeEnv({ "global/a.flac": data });
  throwingEnv.R2.get = async () => {
    throw new Error("The requested range is not satisfiable (10039)");
  };
  const oobThrow = await worker.fetch(
    new Request(u, { headers: { Range: "bytes=5000-6000" } }),
    throwingEnv,
  );
  assert.equal(oobThrow.status, 416);
  assert.equal(oobThrow.headers.get("Content-Range"), "bytes */1024");
});
