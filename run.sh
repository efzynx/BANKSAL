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
#   ./run.sh backup [berkas.db]   # snapshot SQLite konsisten (aman saat layanan hidup)
#   ./run.sh restore <berkas.db>  # pulihkan snapshot (layanan harus berhenti)
#   ./run.sh install      # hanya build + pasang unit (tanpa menjalankan)
#   ./run.sh uninstall    # stop + disable + hapus unit (data TIDAK dihapus)
#   ./run.sh --foreground # tanpa systemd: loop auto-restart di latar depan
#   ./run.sh dev          # alias --foreground
#
# Semua yang ditulis skrip ini ada di bawah $HOME (tidak ada yang ke sistem):
#   biner   ~/.local/bin/banksal
#   unit    ~/.config/systemd/user/banksal.service
#   env     <repo>/.env                    (0600, memuat BANKSAL_ADMIN_PASSWORD)
#   data    ~/.local/share/banksal/        (db, cache, .media-secret, run.pid)
#
# Skrip ini TIDAK PERNAH membuat berkas env sendiri. Yang dipakai adalah .env
# yang sudah ada di root repo (sumber tunggal: `cp .env.example .env` lalu isi).
# Unit systemd membaca berkas itu lewat symlink ~/.config/banksal/env, sehingga
# mengedit .env + `./run.sh restart` sudah cukup.
set -euo pipefail

SERVICE="banksal"
REPO_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)

BIN_SRC="$REPO_DIR/bin/$SERVICE"
BIN_DST="$HOME/.local/bin/$SERVICE"
DATA_DIR="$HOME/.local/share/$SERVICE"
CONF_DIR="$HOME/.config/$SERVICE"
# Sumber tunggal adalah .env repo. Berkas env lama (~/.config/banksal/env yang
# dibuat versi sebelumnya) hanya dipakai bila .env repo belum ada, supaya
# instalasi lama tidak mati mendadak.
LEGACY_ENV_FILE="$CONF_DIR/env"
REPO_ENV_FILE="$REPO_DIR/.env"
if [ -f "$REPO_ENV_FILE" ]; then
  ENV_FILE="$REPO_ENV_FILE"
else
  ENV_FILE="$LEGACY_ENV_FILE"
fi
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
  backup       snapshot SQLite ke ~/.local/share/banksal/backups/ (atau path sendiri)
  restore      pulihkan snapshot SQLite (layanan harus berhenti dulu)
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

require_env_file() {
  if [ ! -f "$ENV_FILE" ]; then
    die "berkas env tidak ada: $ENV_FILE
       salin template lalu isi: cp '$ENV_EXAMPLE' '$REPO_ENV_FILE'
       minimal BANKSAL_ADMIN_PASSWORD dan storage (R2_* atau BANKSAL_LIBRARY_DIR) wajib."
  fi
  local mode
  mode=$(stat -c '%a' "$ENV_FILE" 2>/dev/null || printf '?')
  if [ "$mode" != "600" ]; then
    chmod 600 "$ENV_FILE"
    log "Izin $ENV_FILE diperbaiki menjadi 600 (sebelumnya $mode)."
  fi
  if [ -z "$(env_get BANKSAL_ADMIN_PASSWORD)" ] && [ -z "$(env_get BD_ADMIN_PASSWORD)" ]; then
    die "BANKSAL_ADMIN_PASSWORD kosong di $ENV_FILE — banksal akan menolak boot."
  fi
  if [ "$ENV_FILE" != "$REPO_ENV_FILE" ]; then
    warn "memakai env lama $ENV_FILE (repo belum punya .env). Pindahkan isinya ke $REPO_ENV_FILE agar satu sumber."
  fi
  # systemd EnvironmentFile lebih kaku daripada loader .env aplikasi: ia tidak
  # membuang komentar di belakang nilai dan tidak mengenal "export".
  if grep -qE '^[[:space:]]*export[[:space:]]+' "$ENV_FILE"; then
    warn "$ENV_FILE memakai 'export ' — systemd EnvironmentFile tidak mendukungnya; hapus kata 'export'."
  fi
  if grep -qE '^[A-Za-z_][A-Za-z0-9_]*=[^"'"'"']*[[:space:]]+#' "$ENV_FILE"; then
    warn "$ENV_FILE punya komentar di belakang nilai — systemd akan memasukkannya sebagai bagian nilai. Pindahkan komentar ke baris sendiri."
  fi
  return 0
}

# Unit systemd membaca EnvironmentFile=%h/.config/banksal/env. Supaya tetap satu
# sumber, path itu dijadikan symlink ke .env repo — bukan salinan.
sync_unit_env() {
  local target=$CONF_DIR/env cur
  [ "$ENV_FILE" = "$target" ] && return 0
  mkdir -p "$CONF_DIR"
  if [ -L "$target" ]; then
    cur=$(readlink -f -- "$target" 2>/dev/null || true)
    if [ "$cur" = "$(readlink -f -- "$ENV_FILE")" ]; then
      return 0
    fi
    rm -f "$target"
  elif [ -e "$target" ]; then
    # Berkas env lama (bukan symlink): simpan sebagai cadangan, jangan timpa.
    local backup="$target.lama.$(date +%Y%m%d%H%M%S)"
    mv -- "$target" "$backup"
    log "Env lama dipindah ke $backup (sekarang memakai $ENV_FILE)."
  fi
  ln -sfn -- "$ENV_FILE" "$target"
  log "Unit memakai env: $target -> $ENV_FILE"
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
  require_env_file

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
  log "Env          : $ENV_FILE$([ "$ENV_FILE" = "$REPO_ENV_FILE" ] && printf ' (sumber tunggal)' || printf ' (lama)')"
  log "Data         : $DATA_DIR"
  log "Log          : ./run.sh logs"
  log "Kata sandi   : tersimpan di $ENV_FILE — lihat dengan"
  log "               grep ^BANKSAL_ADMIN_PASSWORD= $ENV_FILE"
  log "               (run.sh tidak pernah mencetak nilainya)"
}

cmd_install() {
  ensure_dirs
  require_env_file
  sync_unit_env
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
  require_env_file
  cmd_install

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

# Path DB absolut: BANKSAL_DB_PATH relatif dihitung dari DATA_DIR (WorkingDirectory unit).
db_path() {
  local p
  p=$(env_get BANKSAL_DB_PATH "data/banksal.db")
  p=${p:-data/banksal.db}
  case $p in
    /*) printf '%s' "$p" ;;
    *)  printf '%s/%s' "$DATA_DIR" "$p" ;;
  esac
}

cmd_backup() {
  [ -x "$BIN_DST" ] || die "biner belum terpasang: jalankan ./run.sh install"
  local dest=${1:-}
  if [ -z "$dest" ]; then
    dest="$DATA_DIR/backups/banksal-$(date '+%Y%m%d-%H%M%S').db"
  fi
  [ -f "$(db_path)" ] || die "database tidak ditemukan: $(db_path)"
  mkdir -p "$(dirname -- "$dest")"
  chmod 700 "$(dirname -- "$dest")" 2>/dev/null || true
  "$BIN_DST" backup --db "$(db_path)" --out "$dest"
  log "Ukuran: $(du -h "$dest" | cut -f1)"
  log "Simpan juga .env dan BANKSAL_ENCRYPTION_KEY di tempat aman: tanpa kunci itu"
  log "kredensial BYO R2 dan App Password OpenSubsonic di backup tidak bisa dibuka."
}

cmd_restore() {
  local src=${1:-}
  [ -n "$src" ] || die "pemakaian: ./run.sh restore <berkas.db>"
  [ -f "$src" ] || die "berkas backup tidak ada: $src"
  if [ "$(health_code)" = "200" ]; then
    die "layanan masih berjalan. Jalankan ./run.sh stop dulu, lalu restore, lalu ./run.sh start"
  fi
  local dst
  dst=$(db_path)
  mkdir -p "$(dirname -- "$dst")"
  if [ -f "$dst" ]; then
    local safety="$dst.pre-restore-$(date '+%Y%m%d-%H%M%S')"
    cp -p "$dst" "$safety"
    log "Database lama diamankan: $safety"
  fi
  # WAL/SHM milik database lama tidak boleh dipakai ulang oleh snapshot baru.
  rm -f "$dst-wal" "$dst-shm"
  cp "$src" "$dst"
  chmod 600 "$dst"
  log "Pulih dari $src -> $dst"
  log "Jalankan: ./run.sh start (migrasi skema otomatis berjalan saat boot)"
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
    log "[--]   env            belum ada — salin $ENV_EXAMPLE ke $REPO_ENV_FILE"
    fail=$((fail + 1))
  fi

  # produksi v2: kunci enkripsi, origin SPA, URL publik, mode pustaka
  if [ -f "$ENV_FILE" ]; then
    if [ -n "$(env_get BANKSAL_ENCRYPTION_KEY "")" ]; then
      log "[ok]   enkripsi       BANKSAL_ENCRYPTION_KEY terisi (nilai tidak dicetak)"
    else
      log "[warn] enkripsi       BANKSAL_ENCRYPTION_KEY kosong — Vault BYO R2 & OpenSubsonic nonaktif (openssl rand -base64 32)"
    fi
    if [ -n "$(env_get BANKSAL_WEB_ORIGINS "")" ]; then
      log "[ok]   web origins    $(env_get BANKSAL_WEB_ORIGINS "")"
    else
      log "[warn] web origins    BANKSAL_WEB_ORIGINS kosong — SPA di domain lain akan kena CORS (\"Server tidak terjangkau\")"
    fi
    if [ -z "$(env_get BANKSAL_PUBLIC_BASE_URL "")" ]; then
      log "[warn] public url     BANKSAL_PUBLIC_BASE_URL kosong — isi di produksi agar link absolut pasti https"
    fi
    case $(env_get LIBRARY_MODE "local") in
      local|"") ;;
      *) log "[FAIL] LIBRARY_MODE   v2 hanya mendukung local (hapus baris LIBRARY_MODE)"; fail=$((fail + 1)) ;;
    esac
    if [ -f "$(db_path)" ]; then
      log "[ok]   database       $(db_path)"
    else
      log "[--]   database       belum ada (dibuat saat boot pertama)"
    fi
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
  backup)             cmd_backup "$@" ;;
  restore)            cmd_restore "$@" ;;
  --foreground|foreground|dev)
                      BUILT=0
                      run_foreground ;;
  -h|--help|help)     usage ;;
  *)                  err "perintah tidak dikenal: $cmd"; usage; exit 2 ;;
esac
