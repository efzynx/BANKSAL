# BANKSAL Stream Worker

Cloudflare Worker edge proxy for `streamOnly` tracks stored in the primary server R2 bucket. Serves clamped `206 Partial Content` ranges directly from R2 so VPS audio egress stays near zero without exposing raw presigned R2 URLs.

## Deploy

1. Edit `wrangler.toml`:
   - Set `bucket_name` to your primary BANKSAL R2 bucket.
   - Set `ALLOWED_ORIGINS` to your web console origin(s) (comma-separated, no trailing slash).
2. Generate a shared secret (32+ random bytes):
   ```bash
   openssl rand -hex 32
   ```
3. Store the secret in Cloudflare Workers:
   ```bash
   cd stream-worker
   npx wrangler secret put BANKSAL_STREAM_WORKER_SECRET
   ```
4. Deploy and attach your custom domain (for example `stream.banksal.my.id`):
   ```bash
   npx wrangler deploy
   ```
5. Set the matching env vars on your BANKSAL VPS and restart:
   ```env
   BANKSAL_STREAM_WORKER_URL=https://stream.banksal.my.id
   BANKSAL_STREAM_WORKER_SECRET=<same secret>
   BANKSAL_STREAM_WORKER_TTL=900
   BANKSAL_STREAM_WORKER_MAX_CHUNK_BYTES=4194304
   ```

To roll back immediately to the VPS `/media` fallback, clear both `BANKSAL_STREAM_WORKER_URL` and `BANKSAL_STREAM_WORKER_SECRET` and restart `banksal`.

## Local Tests

```bash
node --test src/index.test.mjs
```
