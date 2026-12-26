#!/usr/bin/env bash
# Pindahkan BANKSAL ke domain mandiri: cetak nilai .env VPS, env Vercel
# (CSP dibangun otomatis saat Vite build dari VITE_API_BASE &
# VITE_STREAM_WORKER_URL), dan rute Cloudflare Tunnel.
#
#   scripts/set-domain.sh <origin-web> <origin-api> [origin-addon] [origin-stream-worker]
#   contoh: scripts/set-domain.sh https://banksal.example.com https://api.banksal.example.com https://addon.banksal.example.com https://stream.banksal.example.com
#
# Syarat: origin-web dan origin-api HARUS same-site (satu registrable domain),
# karena sesi memakai cookie SameSite=Strict.
set -euo pipefail

WEB=${1:-}
API=${2:-}
ADDON=${3:-}
STREAM=${4:-}

die() { printf 'GALAT: %s\n' "$*" >&2; exit 1; }

[ -n "$WEB" ] && [ -n "$API" ] || die "pemakaian: $0 <origin-web> <origin-api> [origin-addon] [origin-stream-worker]"
for o in "$WEB" "$API" ${STREAM:+"$STREAM"}; do
  case $o in
    https://*) ;;
    *) die "origin harus diawali https:// : $o" ;;
  esac
  case ${o#https://} in
    */*|"") die "origin harus murni tanpa path / garis miring akhir: $o" ;;
  esac
done

# Cek same-site secara kasar: dua label domain terakhir harus sama.
reg() { printf '%s' "${1#https://}" | awk -F. '{ if (NF>=2) print $(NF-1)"."$NF; else print $0 }'; }
if [ "$(reg "$WEB")" != "$(reg "$API")" ]; then
  die "origin web ($(reg "$WEB")) dan API ($(reg "$API")) beda registrable domain; cookie SameSite=Strict akan gagal"
fi

API_HOST=${API#https://}
printf '\n== CSP frontend dibangun otomatis dari env Vercel (vercel.json tetap memakai frame-ancestors '\''none'\'')\n'
cat <<EOF

== 1. .env di VPS (lalu ./run.sh restart)
BANKSAL_WEB_ORIGINS=$WEB
BANKSAL_PUBLIC_BASE_URL=$API
TRUSTED_PROXIES=127.0.0.1/32,::1/128
${STREAM:+BANKSAL_STREAM_WORKER_URL=$STREAM
BANKSAL_STREAM_WORKER_SECRET=<samakan dengan wrangler secret put BANKSAL_STREAM_WORKER_SECRET, min. 32 karakter dari openssl rand -hex 32>}
${STREAM:+# Catatan: isi atau kosongkan URL dan SECRET bersamaan agar validasi boot lulus.}

== 2. Vercel (Project Settings -> Environment Variables & Domains, lalu Redeploy)
VITE_API_BASE=$API
${STREAM:+VITE_STREAM_WORKER_URL=$STREAM}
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
