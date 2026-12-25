const DEFAULT_MAX_CHUNK = 4 * 1024 * 1024;
const MIN_CHUNK = 256 * 1024;
const MAX_CHUNK_CEILING = 4 * 1024 * 1024;

const encoder = new TextEncoder();
let cachedSecret = "";
let cachedKey = null;

function mimeForKey(key) {
  const lower = key.toLowerCase();
  if (lower.endsWith(".flac")) return "audio/flac";
  if (lower.endsWith(".m4a") || lower.endsWith(".alac") || lower.endsWith(".mp4")) return "audio/mp4";
  if (lower.endsWith(".mp3")) return "audio/mpeg";
  if (lower.endsWith(".wav")) return "audio/wav";
  if (lower.endsWith(".aif") || lower.endsWith(".aiff")) return "audio/aiff";
  if (lower.endsWith(".ogg") || lower.endsWith(".oga")) return "audio/ogg";
  if (lower.endsWith(".opus")) return "audio/opus";
  return "application/octet-stream";
}

function hexToBytes(hex) {
  if (!/^[0-9a-f]{64}$/i.test(hex)) return null;
  const out = new Uint8Array(32);
  for (let i = 0; i < 32; i++) {
    out[i] = parseInt(hex.slice(i * 2, i * 2 + 2), 16);
  }
  return out;
}

function isSafeObjectKey(key) {
  if (!key || key.startsWith("/") || key.includes("\\") || key.includes("\0")) return false;
  return !key.split("/").some((seg) => seg === "..");
}

function corsHeaders(request, env) {
  const origin = request.headers.get("Origin");
  if (!origin) return {};
  const allowed = (env.ALLOWED_ORIGINS || "")
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);
  if (!allowed.includes(origin)) return {};
  return {
    "Access-Control-Allow-Origin": origin,
    "Access-Control-Allow-Methods": "GET, HEAD, OPTIONS",
    "Access-Control-Allow-Headers": "Range",
    "Access-Control-Expose-Headers": "Accept-Ranges, Content-Range, Content-Length, Content-Type",
    "Access-Control-Max-Age": "600",
    "Vary": "Origin",
  };
}

function baseHeaders(request, env) {
  return {
    "Cache-Control": "private, no-store",
    "X-Content-Type-Options": "nosniff",
    "Accept-Ranges": "bytes",
    ...corsHeaders(request, env),
  };
}

function textResp(status, msg, request, env, extra = {}) {
  return new Response(msg, {
    status,
    headers: {
      "Content-Type": "text/plain; charset=utf-8",
      ...baseHeaders(request, env),
      ...extra,
    },
  });
}

async function getHmacKey(secret) {
  if (cachedKey && cachedSecret === secret) return cachedKey;
  const key = await crypto.subtle.importKey(
    "raw",
    encoder.encode(secret),
    { name: "HMAC", hash: "SHA-256" },
    false,
    ["verify"],
  );
  cachedSecret = secret;
  cachedKey = key;
  return key;
}

function parseRange(header, maxChunk) {
  if (!header) return null;
  const m = /^bytes=(\d*)-(\d*)$/.exec(header.trim());
  if (!m) return { invalid: true };
  const [, rawStart, rawEnd] = m;
  if (rawStart === "" && rawEnd === "") return { invalid: true };
  if (rawStart === "") {
    const suffixLen = Number(rawEnd);
    if (!Number.isSafeInteger(suffixLen) || suffixLen <= 0) return { invalid: true };
    return { suffix: Math.min(suffixLen, maxChunk) };
  }
  const start = Number(rawStart);
  if (!Number.isSafeInteger(start) || start < 0) return { invalid: true };
  if (rawEnd === "") {
    return { start, end: start + maxChunk - 1 };
  }
  const end = Number(rawEnd);
  if (!Number.isSafeInteger(end) || end < start) return { invalid: true };
  return { start, end: Math.min(end, start + maxChunk - 1) };
}

function clampMaxChunk(raw, envMaxRaw) {
  const envMax = Number(envMaxRaw);
  const ceiling =
    Number.isSafeInteger(envMax) && envMax >= MIN_CHUNK
      ? Math.min(envMax, MAX_CHUNK_CEILING)
      : DEFAULT_MAX_CHUNK;
  const reqMax = Number(raw);
  if (!Number.isSafeInteger(reqMax) || reqMax <= 0) return ceiling;
  return Math.max(MIN_CHUNK, Math.min(reqMax, ceiling));
}

export default {
  async fetch(request, env) {
    if (request.method === "OPTIONS") {
      return new Response(null, { status: 204, headers: baseHeaders(request, env) });
    }
    if (request.method !== "GET" && request.method !== "HEAD") {
      return textResp(405, "Method not allowed", request, env);
    }
    const secret = typeof env.BANKSAL_STREAM_WORKER_SECRET === "string"
      ? env.BANKSAL_STREAM_WORKER_SECRET.trim()
      : "";
    if (!secret || !env.R2) {
      return textResp(500, "Worker misconfigured", request, env);
    }

    const url = new URL(request.url);
    if (url.searchParams.get("download") === "1") {
      return textResp(403, "Downloads disabled", request, env);
    }

    const key = url.searchParams.get("key") || "";
    const tid = url.searchParams.get("tid") || "";
    const uid = url.searchParams.get("uid") || "";
    const expRaw = url.searchParams.get("exp") || "";
    const maxRaw = url.searchParams.get("max") || "";
    const sigHex = url.searchParams.get("sig") || "";

    if (!isSafeObjectKey(key) || !tid || !uid || !/^\d+$/.test(expRaw) || !/^\d+$/.test(maxRaw)) {
      return textResp(403, "Invalid stream signature", request, env);
    }
    const exp = Number(expRaw);
    const nowSec = Math.floor((typeof env.NOW_MS === "number" ? env.NOW_MS : Date.now()) / 1000);
    if (!Number.isSafeInteger(exp) || exp < nowSec) {
      return textResp(403, "Stream URL expired", request, env);
    }

    const sigBytes = hexToBytes(sigHex);
    if (!sigBytes) {
      return textResp(403, "Invalid stream signature", request, env);
    }

    // Payload format must match signStreamWorkerURL in internal/console/api_player.go.
    const payload = `${key}\n${tid}\n${uid}\n${expRaw}\n${maxRaw}`;
    const hmacKey = await getHmacKey(secret);
    const valid = await crypto.subtle.verify("HMAC", hmacKey, sigBytes, encoder.encode(payload));
    if (!valid) {
      return textResp(403, "Invalid stream signature", request, env);
    }

    const maxChunk = clampMaxChunk(maxRaw, env.MAX_CHUNK_BYTES);

    if (request.method === "HEAD") {
      const meta = await env.R2.head(key);
      if (!meta) return textResp(404, "Not found", request, env);
      return new Response(null, {
        status: 200,
        headers: {
          ...baseHeaders(request, env),
          "Content-Type": meta.httpMetadata?.contentType || mimeForKey(key),
          "Content-Length": String(meta.size),
        },
      });
    }

    const parsed = parseRange(request.headers.get("Range"), maxChunk);
    if (!parsed) {
      return textResp(403, "Range header required", request, env);
    }
    if (parsed.invalid) {
      return textResp(416, "Invalid range", request, env);
    }

    const r2Range = parsed.suffix
      ? { suffix: parsed.suffix }
      : { offset: parsed.start, length: parsed.end - parsed.start + 1 };

    let obj;
    try {
      obj = await env.R2.get(key, { range: r2Range });
    } catch (err) {
      const msg = String(err?.message || err || "");
      if (msg.includes("10039") || /satisfiable/i.test(msg)) {
        const meta = await env.R2.head(key);
        if (!meta) return textResp(404, "Not found", request, env);
        return textResp(416, "Range not satisfiable", request, env, {
          "Content-Range": `bytes */${meta.size}`,
        });
      }
      throw err;
    }
    if (!obj) {
      return textResp(404, "Not found", request, env);
    }
    const size = obj.size;
    if (size <= 0) {
      if (obj.body?.cancel) await obj.body.cancel();
      return textResp(416, "Range not satisfiable", request, env, {
        "Content-Range": "bytes */0",
      });
    }

    let start = parsed.suffix ? Math.max(0, size - parsed.suffix) : parsed.start;
    if (start >= size) {
      if (obj.body?.cancel) await obj.body.cancel();
      return textResp(416, "Range not satisfiable", request, env, {
        "Content-Range": `bytes */${size}`,
      });
    }
    const end = parsed.suffix ? size - 1 : Math.min(parsed.end, size - 1);
    const length = end - start + 1;
    if (obj.range && typeof obj.range.offset === "number" && typeof obj.range.length === "number") {
      if (obj.range.offset !== start || obj.range.length !== length) {
        if (obj.body?.cancel) await obj.body.cancel();
        return textResp(416, "Range mismatch", request, env, {
          "Content-Range": `bytes */${size}`,
        });
      }
    }

    return new Response(obj.body, {
      status: 206,
      headers: {
        ...baseHeaders(request, env),
        "Content-Type": obj.httpMetadata?.contentType || mimeForKey(key),
        "Content-Range": `bytes ${start}-${end}/${size}`,
        "Content-Length": String(length),
      },
    });
  },
};
