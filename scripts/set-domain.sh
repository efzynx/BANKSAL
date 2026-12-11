#!/usr/bin/env bash
# Pindahkan BANKSAL ke domain mandiri: perbarui CSP Vercel sesuai origin API
# baru, lalu cetak nilai .env VPS, env Vercel, dan rute Cloudflare Tunnel.
#
#   scripts/set-domain.sh <origin-web> <origin-api> [origin-addon]
#   contoh: scripts/set-domain.sh https://banksal.example.com https://api.banksal.example.com
#
# Syarat: origin-web dan origin-api HARUS same-site (satu registrable domain),
# karena sesi memakai cookie SameSite=Strict.
set -euo pipefail

REPO_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
VERCEL_JSON="$REPO_DIR/frontend/vercel.json"

WEB=${1:-}
API=${2:-}
ADDON=${3:-}

die() { printf 'GALAT: %s\n' "$*" >&2; exit 1; }

[ -n "$WEB" ] && [ -n "$API" ] || die "pemakaian: $0 <origin-web> <origin-api> [origin-addon]"
for o in "$WEB" "$API"; do
  case $o in
    https://*) ;;
    *) die "origin harus diawali https:// : $o" ;;
  esac
  case ${o#https://} in
    */*|"") die "origin harus murni tanpa path / garis miring akhir: $o" ;;
  esac
done
command -v node >/dev/null 2>&1 || die "node dibutuhkan untuk menulis frontend/vercel.json"

# Cek same-site secara kasar: dua label domain terakhir harus sama.
reg() { printf '%s' "${1#https://}" | awk -F. '{ if (NF>=2) print $(NF-1)"."$NF; else print $0 }'; }
if [ "$(reg "$WEB")" != "$(reg "$API")" ]; then
  die "origin web ($(reg "$WEB")) dan API ($(reg "$API")) beda registrable domain; cookie SameSite=Strict akan gagal"
fi

WEB="$WEB" API="$API" VERCEL_JSON="$VERCEL_JSON" node -e '
const fs = require("fs");
const f = process.env.VERCEL_JSON;
const api = process.env.API;
const j = JSON.parse(fs.readFileSync(f, "utf8"));
const csp = [
  "default-src \x27self\x27",
  "script-src \x27self\x27 \x27sha256-1O1d4tPtgXbwDU6VVyQX7nPLkDeSOEyF8Egb2sNePeg=\x27",
  `img-src \x27self\x27 data: blob: ${api}`,
  `media-src \x27self\x27 blob: https://*.r2.cloudflarestorage.com ${api}`,
  "style-src \x27self\x27 \x27unsafe-inline\x27",
  `connect-src \x27self\x27 ${api} https://*.r2.cloudflarestorage.com`,
  "worker-src \x27self\x27",
  "frame-ancestors \x27none\x27",
].join("; ");
let hit = false;
for (const block of j.headers || []) {
  for (const h of block.headers || []) {
    if (h.key === "Content-Security-Policy") { h.value = csp; hit = true; }
  }
}
if (!hit) { console.error("header CSP tidak ditemukan di vercel.json"); process.exit(1); }
fs.writeFileSync(f, JSON.stringify(j, null, 2) + "\n");
'

API_HOST=${API#https://}
printf '\n== frontend/vercel.json diperbarui (CSP -> %s)\n' "$API"
cat <<EOF

== 1. .env di VPS (lalu ./run.sh restart)
BANKSAL_WEB_ORIGINS=$WEB
BANKSAL_PUBLIC_BASE_URL=$API
TRUSTED_PROXIES=127.0.0.1/32,::1/128

== 2. Vercel (Project Settings -> Environment Variables & Domains)
VITE_API_BASE=$API
Custom domain: ${WEB#https://}

== 3. Cloudflare Tunnel (Public Hostname)
$API_HOST -> http://localhost:8080
${ADDON:+${ADDON#https://} -> http://localhost:8081}

== 4. Verifikasi CORS
curl -i -X OPTIONS $API/api/v1/session \\
  -H 'Origin: $WEB' -H 'Access-Control-Request-Method: POST'
# harus 204 dengan Access-Control-Allow-Origin: $WEB

Catatan: sesi lama (cookie banksal_session di domain lama) tidak ikut pindah;
semua pengguna cukup login ulang. API token bks_pat_* dan App Password
OpenSubsonic tetap valid selama BANKSAL_ENCRYPTION_KEY tidak diganti.
EOF
