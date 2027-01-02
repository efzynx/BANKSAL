# Installing BANKSAL from a Prebuilt Release Archive

This archive contains a statically linked Linux binary (`banksal`), a sample environment file (`.env.example`), and `systemd --user` unit files. Use this guide for prebuilt binary installations; source-checkout commands (`./run.sh`) are not included in release archives.

## 1. Verify Checksums (Optional)

If you downloaded `SHA256SUMS.txt` alongside the archive:

```bash
sha256sum -c --ignore-missing SHA256SUMS.txt
```

## 2. Install the Binary and Data Directories

Install for the current user (`~/.local/bin/banksal`, matching `packaging/banksal.service`):

```bash
install -Dm755 banksal ~/.local/bin/banksal
mkdir -p ~/.local/share/banksal ~/.config/banksal
~/.local/bin/banksal version
```

If you prefer a system-wide binary at `/usr/bin/banksal`, install the binary there and also install the ExecStart drop-in:

```bash
sudo install -Dm755 banksal /usr/bin/banksal
mkdir -p ~/.config/systemd/user/banksal.service.d
install -Dm644 packaging/10-execstart.conf ~/.config/systemd/user/banksal.service.d/10-execstart.conf
```

## 3. Configure the Environment File

Copy `.env.example` to `~/.config/banksal/env` and restrict permissions:

```bash
install -Dm600 .env.example ~/.config/banksal/env
$EDITOR ~/.config/banksal/env
```

Set at minimum:

- `BANKSAL_ADMIN_PASSWORD` — initial owner password (used only when the `users` table is empty)
- `BANKSAL_ENCRYPTION_KEY` — 32-byte base64 key (`openssl rand -base64 32`); back it up and never rotate it after storing BYO R2 or Subsonic secrets
- `BANKSAL_WEB_ORIGINS` and `BANKSAL_PUBLIC_BASE_URL` — your frontend and API origins
- Audio storage: either Cloudflare R2 (`R2_ACCOUNT_ID`, `R2_ACCESS_KEY_ID`, `R2_SECRET_ACCESS_KEY`, `R2_BUCKET`) or local disk (`BANKSAL_LIBRARY_DIR`)

## 4. Install and Start the `systemd --user` Service

```bash
install -Dm644 packaging/banksal.service ~/.config/systemd/user/banksal.service
systemctl --user daemon-reload
systemctl --user enable --now banksal
systemctl --user status banksal
```

To view logs:

```bash
journalctl --user -u banksal -f
```

Without `systemd --user`, export variables from `~/.config/banksal/env` and run `~/.local/bin/banksal` directly from `~/.local/share/banksal`.

## 5. Common Operations

- Import local music: `~/.local/bin/banksal import --dir ~/Music --upload`
- Consistent SQLite backup: `~/.local/bin/banksal backup --out ~/banksal-backup.db`
- Reverse proxy, Cloudflare Tunnel, Stream Worker, and Vercel frontend setup: see the full deployment guide in the repository (`docs/DEPLOY.md`).
