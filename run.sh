#!/usr/bin/env bash
# banksal — runner 24/7.
#
# Satu perintah untuk membangun, memasang, dan menjalankan banksal sebagai
# layanan yang hidup terus (auto-restart saat crash dan saat reboot):
#
#   ./run.sh start        # build + pasang unit + enable --now  (default)
#   ./run.sh status       # status unit + healthz + PID
#   ./run.sh logs         # journalctl -f (atau tail di mode latar depan)
#   ./run.sh stop
#   ./run.sh restart
#   ./run.sh doctor       # cek prasyarat: go, curl, systemd, linger, port, env
#   ./run.sh install      # hanya build + pasang unit (tanpa menjalankan)
#   ./run.sh uninstall    # stop + disable + hapus unit (data TIDAK dihapus)
#   ./run.sh --foreground # tanpa systemd: loop auto-restart di latar depan
#   ./run.sh dev          # alias --foreground
#
# Semua yang ditulis skrip ini ada di bawah $HOME (tidak ada yang ke sistem):
#   biner   ~/.local/bin/banksal
#   unit    ~/.config/systemd/user/banksal.service
#   env     ~/.config/banksal/env          (0600, memuat BANKSAL_ADMIN_PASSWORD)
#   data    ~/.local/share/banksal/        (db, cache, .media-secret, run.pid)
#
# Skrip ini TIDAK mencetak BANKSAL_ADMIN_PASSWORD. Nilainya dibuat acak saat
# pertama dijalankan dan hanya bisa dibaca dari berkas env di atas.
set -euo pipefail

SERVICE="banksal"
REPO_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)

BIN_SRC="$REPO_DIR/bin/$SERVICE"
BIN_DST="$HOME/.local/bin/$SERVICE"
DATA_DIR="$HOME/.local/share/$SERVICE"
CONF_DIR="$HOME/.config/$SERVICE"
ENV_FILE="$CONF_DIR/env"
UNIT_SRC="$REPO_DIR/packaging/$SERVICE.service"
UNIT_DIR="$HOME/.config/systemd/user"
UNIT_DST="$UNIT_DIR/$SERVICE.service"
ENV_EXAMPLE="$REPO_DIR/.env.example"

PID_FILE="$DATA_DIR/run.pid"        # PID runner --foreground
CHILD_PID_FILE="$DATA_DIR/run.child.pid"
FG_LOG="$DATA_DIR/run.log"         # log mode latar depan (dipakai `logs`)

RESTART_DELAY=2                    # jeda sebelum menghidupkan ulang (mode latar depan)
HEALTH_TRIES=30                    # 30 x 1 detik
DEFAULT_PORTAL_ADDR=":8080"
DEFAULT_ADDON_ADDR=":8081"

# ── Keluaran ─────────────────────────────────────────────────────────────────
log()  { printf '%s\n' "$*"; }
warn() { printf 'PERINGATAN: %s\n' "$*" >&2; }
err()  { printf 'GALAT: %s\n' "$*" >&2; }
die()  { err "$*"; exit 1; }

usage() {
  cat <<'EOF'
Pemakaian: ./run.sh [perintah]

Perintah:
  start        bangun bila perlu, pasang unit, enable --now, tunggu /healthz
  install      hanya bangun biner + pasang unit (tanpa menjalankan layanan)
  stop         hentikan layanan (systemd atau runner latar depan)
  restart      stop lalu start
  status       status unit systemd + /healthz + PID
  logs         ikuti log (journalctl --user -u banksal -f)
  doctor       periksa prasyarat dan konfigurasi, cetak ringkasan
  uninstall    stop, disable, hapus unit; data dan env tetap
  --foreground jalankan di latar depan dengan loop auto-restart (tanpa systemd)
  dev          alias --foreground

Tanpa argumen = start.
EOF
}

# ── Berkas env ───────────────────────────────────────────────────────────────
# Baca satu nilai dari berkas env tanpa mengeksekusinya.
env_get() {
  local key=$1 def=${2:-} line val
  if [ ! -f "$ENV_FILE" ]; then
    printf '%s' "$def"
    return 0
  fi
  while IFS= read -r line || [ -n "$line" ]; do
    line=${line%$'\r'}
    case $line in
      "$key="*)
        val=${line#"$key="}
        case $val in
          \"*\") val=${val#\"}; val=${val%\"} ;;
          \'*\') val=${val#\'}; val=${val%\'} ;;
        esac
        printf '%s' "$val"
        return 0
        ;;
    esac
  done < "$ENV_FILE"
  printf '%s' "$def"
}

portal_addr() { local v; v=$(env_get BANKSAL_PORTAL_ADDR "$DEFAULT_PORTAL_ADDR"); printf '%s' "${v:-$DEFAULT_PORTAL_ADDR}"; }
addon_addr()  { local v; v=$(env_get BANKSAL_ADDON_ADDR "$DEFAULT_ADDON_ADDR");   printf '%s' "${v:-$DEFAULT_ADDON_ADDR}"; }

# ":8080" -> "8080"; "127.0.0.1:8080" -> "8080".
addr_port() {
  local a=${1##*:}
  printf '%s' "${a:-8080}"
}

# Host untuk curl: 0.0.0.0 / /* / kosong tidak bisa dihubungi, pakai loopback.
addr_host() {
  local h=${1%:*}
  case $h in
    ""|"0.0.0.0"|"*"|"::"|"[::]") printf '127.0.0.1' ;;
    *) printf '%s' "$h" ;;
  esac
}

portal_url()     { printf 'http://%s:%s/' "$(addr_host "$(portal_addr)")" "$(addr_port "$(portal_addr)")"; }
portal_health()  { printf 'http://%s:%s/healthz' "$(addr_host "$(portal_addr)")" "$(addr_port "$(portal_addr)")"; }
addon_url()      { printf 'http://%s:%s/<key>/manifest.json' "$(addr_host "$(addon_addr)")" "$(addr_port "$(addon_addr)")"; }

health_code() {
  local code
  code=$(curl -s -o /dev/null --max-time 3 -w '%{http_code}' "$(portal_health)" 2>/dev/null) || code="000"
  printf '%s' "${code:-000}"
}

wait_healthy() {
  local i=0 code
  while [ "$i" -lt "$HEALTH_TRIES" ]; do
    code=$(health_code)
    if [ "$code" = "200" ]; then
      return 0
    fi
    i=$((i + 1))
    sleep 1
  done
  return 1
}

# ── Prasyarat ────────────────────────────────────────────────────────────────
have_systemd_user() {
  command -v systemctl >/dev/null 2>&1 || return 1
  # show-environment gagal bila tidak ada user manager (container, WSL tanpa
  # systemd, dsb) — itu tanda kita harus jatuh ke mode latar depan.
  systemctl --user show-environment >/dev/null 2>&1 || return 1
  return 0
}

user_name() { id -un; }

ensure_dirs() {
  mkdir -p "$DATA_DIR/data" "$CONF_DIR" "$UNIT_DIR" "$(dirname -- "$BIN_DST")"
  # DB berisi hash key dan kata sandi: direktori data hanya untuk pemiliknya
  # (UMask=0077 di unit hanya mengatur berkas, bukan direktori yang dibuat di sini).
  chmod 700 "$DATA_DIR" "$DATA_DIR/data" "$CONF_DIR" 2>/dev/null || true
}

random_hex24() {
  local out=""
  if command -v openssl >/dev/null 2>&1; then
    out=$(openssl rand -hex 12 2>/dev/null) || out=""
  fi
  if [ -z "$out" ]; then
    # Cadangan tanpa openssl: 12 byte dari /dev/urandom -> 24 heksadesimal.
    out=$(od -An -tx1 -N12 /dev/urandom | tr -d ' \n')
  fi
  [ "${#out}" -eq 24 ] || die "gagal membuat kata sandi acak 24 heksadesimal"
  printf '%s' "$out"
}

ensure_env_file() {
  if [ -f "$ENV_FILE" ]; then
    local mode
    mode=$(stat -c '%a' "$ENV_FILE" 2>/dev/null || printf '?')
    if [ "$mode" != "600" ]; then
      chmod 600 "$ENV_FILE"
      log "Izin $ENV_FILE diperbaiki menjadi 600 (sebelumnya $mode)."
    fi
    return 1
  fi

  local pw tmp
  pw=$(random_hex24)
  tmp=$(mktemp "$ENV_FILE.XXXXXX")
  chmod 600 "$tmp"
  {
    printf '# banksal — konfigurasi operasional.\n'
    printf '# Dibuat otomatis oleh run.sh pada %s.\n' "$(date -Is)"
    printf '# Berkas ini memuat BANKSAL_ADMIN_PASSWORD: jangan di-commit, jangan dibagikan.\n'
    printf '# Lihat nilainya:  grep ^BANKSAL_ADMIN_PASSWORD= %s\n' "$ENV_FILE"
    printf '# Ubah lalu terapkan:  ./run.sh restart\n\n'
    if [ -f "$ENV_EXAMPLE" ]; then
      # Template lengkap (komentar + default), kecuali kunci yang diisi di bawah.
      grep -v -E '^[[:space:]]*(BANKSAL_ADMIN_PASSWORD|BANKSAL_PORTAL_ADDR|BANKSAL_ADDON_ADDR|BANKSAL_DB_PATH|BANKSAL_CACHE_DIR|BANKSAL_INSECURE)=' "$ENV_EXAMPLE" || true
    else
      warn "template $ENV_EXAMPLE tidak ada; menulis env minimal"
    fi
    printf '\n# ── Diisi run.sh ──────────────────────────────────────────────────────\n'
    printf '# Kedua listener di semua antarmuka supaya bisa diakses dari HP/LAN.\n'
    printf '# Batasi dengan firewall/Tailscale/Caddy; jangan buka ke internet publik.\n'
    printf 'BANKSAL_PORTAL_ADDR=%s\n' "$DEFAULT_PORTAL_ADDR"
    printf 'BANKSAL_ADDON_ADDR=%s\n' "$DEFAULT_ADDON_ADDR"
    printf '# Path absolut: tidak bergantung pada direktori kerja proses.\n'
    printf 'BANKSAL_DB_PATH=%s\n' "$DATA_DIR/data/$SERVICE.db"
    printf 'BANKSAL_CACHE_DIR=%s\n' "$DATA_DIR/.cache"
    printf '# 1 = cookie sesi tanpa flag Secure. Benar untuk akses http di mesin ini\n'
    printf '# (localhost/LAN). Di belakang HTTPS set 0 lalu ./run.sh restart.\n'
    printf 'BANKSAL_INSECURE=1\n'
    printf '# Kata sandi operator, dibuat acak 24 heksadesimal. Ganti bila mau.\n'
    printf 'BANKSAL_ADMIN_PASSWORD=%s\n' "$pw"
  } > "$tmp"
  mv -f "$tmp" "$ENV_FILE"
  chmod 600 "$ENV_FILE"
  unset pw
  return 0
}

# ── Build & pasang ───────────────────────────────────────────────────────────
needs_build() {
  [ -x "$BIN_DST" ] || return 0
  [ -f "$BIN_SRC" ] || return 0
  local newer
  newer=$(find "$REPO_DIR/cmd" "$REPO_DIR/internal" "$REPO_DIR/web" \
                "$REPO_DIR/go.mod" "$REPO_DIR/go.sum" \
                -newer "$BIN_SRC" -print -quit 2>/dev/null) || newer=""
  [ -n "$newer" ]
}

build_binary() {
  command -v go >/dev/null 2>&1 || die "go tidak ditemukan. Pasang Go 1.27 lalu ulangi."
  local ver
  ver=$(sed -n 's/^pkgver=//p' "$REPO_DIR/packaging/PKGBUILD" 2>/dev/null | head -1)
  [ -n "$ver" ] || ver=dev
  log "Membangun biner statis (CGO_ENABLED=0 go build -trimpath -ldflags \"-s -w -X ...console.Version=$ver\")..."
  mkdir -p "$REPO_DIR/bin"
  ( cd "$REPO_DIR" && CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w -X github.com/efzynx/banksal/internal/console.Version=$ver" \
      -o "bin/$SERVICE" ./cmd/banksal )
  install -Dm755 "$BIN_SRC" "$BIN_DST"
  log "Biner terpasang: $BIN_DST"
  BUILT=1
}

install_unit() {
  [ -f "$UNIT_SRC" ] || die "unit tidak ditemukan: $UNIT_SRC"
  # Unit memakai %h (home user) sehingga tidak perlu substitusi path; %h
  # di-resolve oleh systemd ke $HOME milik user yang menjalankannya.
  if ! cmp -s "$UNIT_SRC" "$UNIT_DST"; then
    mkdir -p "$UNIT_DIR"
    install -Dm644 "$UNIT_SRC" "$UNIT_DST"
    log "Unit terpasang: $UNIT_DST"
    RELOAD_NEEDED=1
  fi
  if have_systemd_user && [ "${RELOAD_NEEDED:-0}" -eq 1 ]; then
    systemctl --user daemon-reload
    log "systemctl --user daemon-reload selesai."
    RELOAD_NEEDED=0
  fi
}

enable_linger() {
  command -v loginctl >/dev/null 2>&1 || {
    warn "loginctl tidak ada: unit hanya hidup selama sesi login."
    return 0
  }
  local who linger
  who=$(user_name)
  linger=$(loginctl show-user "$who" -p Linger --value 2>/dev/null) || linger=""
  if [ "$linger" = "yes" ]; then
    log "Linger sudah aktif: layanan hidup setelah logout dan reboot."
    return 0
  fi
  if loginctl enable-linger "$who" 2>/dev/null; then
    log "Linger diaktifkan untuk $who: layanan hidup setelah logout dan reboot."
  else
    warn "Gagal mengaktifkan linger. Jalankan manual: sudo loginctl enable-linger $who"
  fi
}

# ── Mode latar depan (tanpa systemd) ─────────────────────────────────────────
load_env() {
  [ -f "$ENV_FILE" ] || return 0
  set -a
  # shellcheck disable=SC1090  # path berkas env baru diketahui saat runtime
  . "$ENV_FILE"
  set +a
}

run_foreground() {
  ensure_dirs
  if [ ! -x "$BIN_DST" ] || needs_build; then
    build_binary
  fi
  ensure_env_file >/dev/null || true

  local child=0 stopping=0 rc=0
  fg_stop() {
    stopping=1
    if [ "$child" -gt 0 ]; then
      kill -TERM "$child" 2>/dev/null || true
    fi
  }
  trap fg_stop INT TERM

  printf '%s\n' "$$" > "$PID_FILE"
  log "Mode latar depan: auto-restart aktif (jeda ${RESTART_DELAY} detik)."
  log "PID runner: $$   berkas PID: $PID_FILE"
  log "Hentikan dengan Ctrl+C atau ./run.sh stop."
  log ""

  while [ "$stopping" -eq 0 ]; do
    load_env
    ( cd "$DATA_DIR" && exec "$BIN_DST" ) > >(tee -a "$FG_LOG") 2>&1 &
    child=$!
    printf '%s\n' "$child" > "$CHILD_PID_FILE"
    log "banksal jalan sebagai PID $child ($(date '+%H:%M:%S'))"
    if wait "$child"; then
      rc=0
    else
      rc=$?
    fi
    child=0
    rm -f "$CHILD_PID_FILE"
    if [ "$stopping" -eq 1 ]; then
      break
    fi
    log "banksal berhenti dengan status $rc. Menghidupkan ulang dalam ${RESTART_DELAY} detik..."
    sleep "$RESTART_DELAY" &
    wait $! 2>/dev/null || true
  done

  rm -f "$PID_FILE" "$CHILD_PID_FILE"
  log "Runner latar depan berhenti."
}

# ── Perintah ─────────────────────────────────────────────────────────────────
print_access() {
  log ""
  log "Portal admin : $(portal_url)"
  log "Addon        : $(addon_url)"
  log "Health       : $(portal_health)"
  log "Env          : $ENV_FILE (0600)"
  log "Data         : $DATA_DIR"
  log "Log          : ./run.sh logs"
  log "Kata sandi   : tersimpan di $ENV_FILE — lihat dengan"
  log "               grep ^BANKSAL_ADMIN_PASSWORD= $ENV_FILE"
  log "               (run.sh tidak pernah mencetak nilainya)"
}

cmd_install() {
  ensure_dirs
  if needs_build; then
    build_binary
  else
    log "Biner sudah terbaru: $BIN_DST"
  fi
  install_unit
  if have_systemd_user; then
    enable_linger
  else
    warn "systemd user tidak tersedia: unit dipasang, tapi layanan harus dijalankan dengan ./run.sh --foreground"
  fi
}

cmd_start() {
  ensure_dirs
  cmd_install
  if ensure_env_file; then
    log "Berkas env baru dibuat: $ENV_FILE (0600, BANKSAL_ADMIN_PASSWORD acak)."
  else
    log "Berkas env sudah ada: $ENV_FILE"
  fi

  if ! have_systemd_user; then
    warn "systemd user tidak tersedia di mesin ini; beralih ke ./run.sh --foreground."
    run_foreground
    return 0
  fi

  if systemctl --user is-active --quiet "$SERVICE" && [ "${BUILT:-0}" -eq 1 ]; then
    log "Biner berubah, me-restart unit..."
    systemctl --user restart "$SERVICE"
  else
    systemctl --user enable --now "$SERVICE"
  fi
  log "Menunggu /healthz sehat (maks ${HEALTH_TRIES} detik)..."
  if wait_healthy; then
    log "Sehat: $(portal_health) -> 200"
  else
    err "Layanan tidak sehat setelah ${HEALTH_TRIES} detik (kode terakhir: $(health_code))."
    systemctl --user status "$SERVICE" --no-pager -n 20 || true
    die "Periksa log: ./run.sh logs"
  fi
  print_access
}

cmd_stop() {
  local stopped=0 pid i
  if [ -f "$PID_FILE" ]; then
    pid=$(cat "$PID_FILE" 2>/dev/null || true)
    if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
      log "Menghentikan runner latar depan (PID $pid)..."
      kill -TERM "$pid" 2>/dev/null || true
      i=0
      while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 25 ]; do
        sleep 1
        i=$((i + 1))
      done
      if kill -0 "$pid" 2>/dev/null; then
        warn "Runner tidak berhenti dalam 25 detik, kirim SIGKILL."
        kill -KILL "$pid" 2>/dev/null || true
      fi
      stopped=1
    fi
    rm -f "$PID_FILE"
  fi
  if [ -f "$CHILD_PID_FILE" ]; then
    pid=$(cat "$CHILD_PID_FILE" 2>/dev/null || true)
    if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
      kill -TERM "$pid" 2>/dev/null || true
    fi
    rm -f "$CHILD_PID_FILE"
  fi
  if have_systemd_user && [ -f "$UNIT_DST" ]; then
    if systemctl --user is-active --quiet "$SERVICE"; then
      log "Menghentikan unit systemd $SERVICE..."
      systemctl --user stop "$SERVICE"
      stopped=1
    fi
  fi
  if [ "$stopped" -eq 1 ]; then
    log "banksal berhenti."
  else
    log "banksal sudah tidak berjalan."
  fi
}

cmd_restart() {
  cmd_stop
  cmd_start
}

cmd_status() {
  log "Repositori   : $REPO_DIR"
  log "Biner        : $BIN_DST$([ -x "$BIN_DST" ] || printf ' (belum ada)')"
  log "Unit         : $UNIT_DST$([ -f "$UNIT_DST" ] || printf ' (belum dipasang)')"
  log "Env          : $ENV_FILE$([ -f "$ENV_FILE" ] && printf ' (izin %s)' "$(stat -c '%a' "$ENV_FILE" 2>/dev/null || printf '?')" || printf ' (belum ada)')"
  log "Data         : $DATA_DIR"
  log ""

  if have_systemd_user && [ -f "$UNIT_DST" ]; then
    local active enabled mainpid restarts
    active=$(systemctl --user is-active "$SERVICE" 2>/dev/null || true)
    enabled=$(systemctl --user is-enabled "$SERVICE" 2>/dev/null || true)
    mainpid=$(systemctl --user show -p MainPID --value "$SERVICE" 2>/dev/null || true)
    restarts=$(systemctl --user show -p NRestarts --value "$SERVICE" 2>/dev/null || true)
    log "Systemd      : aktif=$active  enabled=$enabled  MainPID=${mainpid:-0}  NRestarts=${restarts:-0}"
  else
    log "Systemd      : tidak tersedia (pakai mode latar depan)"
  fi

  if [ -f "$PID_FILE" ]; then
    local pid
    pid=$(cat "$PID_FILE" 2>/dev/null || true)
    if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
      log "Runner fg    : hidup (PID $pid)"
    else
      log "Runner fg    : berkas PID basi ($PID_FILE)"
    fi
  else
    log "Runner fg    : tidak berjalan"
  fi

  local code
  code=$(health_code)
  log "Healthz      : $code ($(portal_health))"
  log "Portal       : $(portal_url)"
  log "Addon        : $(addon_url)"
  if [ "$code" != "200" ] && have_systemd_user && systemctl --user is-active --quiet "$SERVICE"; then
    warn "unit aktif tetapi healthz $code — periksa ./run.sh logs"
  fi
}

cmd_logs() {
  if have_systemd_user && [ -f "$UNIT_DST" ] && systemctl --user is-active --quiet "$SERVICE"; then
    log "journalctl --user -u $SERVICE -f  (Ctrl+C untuk keluar)"
    exec journalctl --user -u "$SERVICE" -f -n 100
  fi
  if [ -f "$FG_LOG" ]; then
    log "tail -f $FG_LOG  (Ctrl+C untuk keluar)"
    exec tail -n 100 -F "$FG_LOG"
  fi
  if have_systemd_user && [ -f "$UNIT_DST" ]; then
    log "Unit tidak aktif; menampilkan log terakhir dari journald."
    exec journalctl --user -u "$SERVICE" -n 100 --no-pager
  fi
  die "belum ada log: layanan belum pernah dijalankan lewat run.sh"
}

cmd_uninstall() {
  local purge=0 arg
  for arg in "$@"; do
    case $arg in
      --purge) purge=1 ;;
      *) die "argumen uninstall tidak dikenal: $arg (pakai --purge untuk menghapus data)" ;;
    esac
  done

  cmd_stop

  if have_systemd_user && [ -f "$UNIT_DST" ]; then
    systemctl --user disable "$SERVICE" 2>/dev/null || true
    rm -f "$UNIT_DST"
    systemctl --user daemon-reload
    log "Unit dihapus: $UNIT_DST (daemon-reload selesai)."
  else
    rm -f "$UNIT_DST"
    log "Unit dihapus (systemd user tidak tersedia, daemon-reload dilewati)."
  fi

  log "Biner tetap di $BIN_DST (hapus manual bila perlu)."
  log "Env  tetap di $ENV_FILE (memuat BANKSAL_ADMIN_PASSWORD)."
  log "Data tetap di $DATA_DIR — TIDAK dihapus."

  if [ "$purge" -eq 1 ]; then
    log ""
    warn "Anda meminta --purge: SEMUA data (database, cache, .media-secret) akan hilang."
    printf 'Ketik "hapus-data" untuk melanjutkan: '
    local answer=""
    read -r answer || true
    if [ "$answer" = "hapus-data" ]; then
      rm -rf "$DATA_DIR"
      log "Data dihapus: $DATA_DIR"
    else
      log "Dibatalkan. Data tetap utuh di $DATA_DIR."
    fi
  else
    log "Untuk menghapus data: ./run.sh uninstall --purge (perlu konfirmasi ketik)."
  fi
}

cmd_doctor() {
  local fail=0
  log "banksal doctor — $(date '+%Y-%m-%d %H:%M:%S %Z')"
  log ""

  # go
  if command -v go >/dev/null 2>&1; then
    log "[ok]   go             $(go env GOVERSION 2>/dev/null || go version)"
  else
    log "[--]   go             tidak ada (hanya perlu bila biner belum dibangun)"
  fi

  # curl
  if command -v curl >/dev/null 2>&1; then
    log "[ok]   curl           $(curl --version | head -1)"
  else
    log "[FAIL] curl           tidak ada — dibutuhkan untuk cek /healthz"
    fail=$((fail + 1))
  fi

  # systemd user
  if have_systemd_user; then
    log "[ok]   systemd user   $SERVICE dapat dijalankan sebagai user unit"
  else
    log "[--]   systemd user   tidak tersedia — pakai ./run.sh --foreground"
  fi

  # linger
  if command -v loginctl >/dev/null 2>&1; then
    local who linger
    who=$(user_name)
    linger=$(loginctl show-user "$who" -p Linger --value 2>/dev/null) || linger="?"
    if [ "$linger" = "yes" ]; then
      log "[ok]   linger         Linger=yes (hidup setelah logout/reboot)"
    else
      log "[warn] linger         Linger=$linger — jalankan: loginctl enable-linger $who"
    fi
  else
    log "[warn] linger         loginctl tidak ada"
  fi

  # biner & unit
  if [ -x "$BIN_DST" ]; then
    log "[ok]   biner          $BIN_DST"
  else
    log "[--]   biner          belum dipasang (./run.sh install)"
  fi
  if [ -f "$UNIT_DST" ]; then
    log "[ok]   unit           $UNIT_DST"
  else
    log "[--]   unit           belum dipasang (./run.sh install)"
  fi

  # env + izin
  if [ -f "$ENV_FILE" ]; then
    local mode pwset
    mode=$(stat -c '%a' "$ENV_FILE" 2>/dev/null || printf '?')
    pwset=$(env_get BANKSAL_ADMIN_PASSWORD "")
    if [ "$mode" = "600" ]; then
      log "[ok]   env            $ENV_FILE (0600)"
    else
      log "[FAIL] env            $ENV_FILE izin $mode, harus 600"
      fail=$((fail + 1))
    fi
    if [ -n "$pwset" ]; then
      log "[ok]   admin password sudah diisi di env file (nilai tidak dicetak)"
    else
      log "[FAIL] admin password BANKSAL_ADMIN_PASSWORD kosong — banksal akan menolak boot"
      fail=$((fail + 1))
    fi
  else
    log "[--]   env            belum ada (./run.sh start membuatnya, 0600)"
  fi

  # port
  if command -v ss >/dev/null 2>&1; then
    local pp ap busy=0 entry
    pp=$(addr_port "$(portal_addr)")
    ap=$(addr_port "$(addon_addr)")
    for entry in "$pp" "$ap"; do
      if ss -lntH 2>/dev/null | awk '{print $4}' | grep -qE "[:.]$entry$"; then
        if have_systemd_user && systemctl --user is-active --quiet "$SERVICE"; then
          log "[ok]   port $entry       dipakai layanan banksal sendiri"
        else
          log "[FAIL] port $entry       sudah dipakai proses lain"
          busy=1
        fi
      else
        log "[ok]   port $entry       bebas"
      fi
    done
    if [ "$busy" -eq 1 ]; then
      fail=$((fail + 1))
      log "         lihat: ss -lntp | grep -E ':($pp|$ap)'"
    fi
  else
    log "[warn] ss             tidak ada, cek port dilewati"
  fi

  # konsistensi versi paket vs biner
  local pkgver gover
  pkgver=$(sed -n 's/^pkgver=//p' "$REPO_DIR/packaging/PKGBUILD" 2>/dev/null | head -1)
  gover=$(sed -n 's/^var Version = "\(.*\)"/\1/p' "$REPO_DIR/internal/console/server.go" 2>/dev/null | head -1)
  if [ -n "$pkgver" ] && [ -n "$gover" ]; then
    if [ "$gover" = "dev" ]; then
      # Build lokal tanpa -ldflags: "dev" adalah nilai yang disepakati (audit §4.3).
      log "[ok]   versi          PKGBUILD=$pkgver, console.Version=dev (nilai rilis disuntik saat build)"
    elif [ "$pkgver" = "$gover" ]; then
      log "[ok]   versi          PKGBUILD=$pkgver, console.Version=$gover"
    else
      log "[warn] versi          PKGBUILD=$pkgver beda dengan console.Version=$gover"
    fi
  fi

  # healthz kalau sedang jalan
  local code
  code=$(health_code)
  if [ "$code" = "200" ]; then
    log "[ok]   healthz        $(portal_health) -> 200"
  else
    log "[--]   healthz        $(portal_health) -> $code (layanan belum jalan)"
  fi

  log ""
  if [ "$fail" -eq 0 ]; then
    log "Ringkasan: tidak ada masalah keras. Siap: ./run.sh start"
  else
    log "Ringkasan: $fail masalah keras — perbaiki dulu sebelum ./run.sh start"
    return 1
  fi
}

# ── Titik masuk ──────────────────────────────────────────────────────────────
BUILT=0
RELOAD_NEEDED=0

cmd=${1:-start}
if [ $# -gt 0 ]; then
  shift
fi

case $cmd in
  start)              cmd_start ;;
  install)            cmd_install ;;
  stop)               cmd_stop ;;
  restart)            cmd_restart ;;
  status)             cmd_status ;;
  logs)               cmd_logs ;;
  uninstall)          cmd_uninstall "$@" ;;
  doctor)             cmd_doctor ;;
  --foreground|foreground|dev)
                      BUILT=0
                      run_foreground ;;
  -h|--help|help)     usage ;;
  *)                  err "perintah tidak dikenal: $cmd"; usage; exit 2 ;;
esac
