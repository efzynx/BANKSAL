# Release Checklist

Maintainer checklist for cutting a BANKSAL + Banksal Player release. Items
here are GitHub settings and release-time decisions that cannot be done from
the repository contents alone.

## GitHub repository settings

- [x] Enable **Private vulnerability reporting** in both repositories
      (Settings -> Code security -> Private vulnerability reporting), so
      `SECURITY.md` reporting works as written.
- [ ] Update the BANKSAL repository description; the current one still
      describes playback through BitChord. Suggested text:
      "Self-hosted lossless music cloud: FLAC/ALAC on local disk or
      Cloudflare R2, web player, OpenSubsonic and native API. Hosted at
      banksal.my.id"
- [ ] Set the BANKSAL website field to `https://banksal.my.id` and refresh
      topics (for example `lossless`, `flac`, `opensubsonic`, `self-hosted`,
      `cloudflare-r2`, `music-server`).
- [ ] Update the Banksal Player repository description. Suggested text:
      "Native lossless/Hi-Res player for BANKSAL: GPUI desktop
      (Linux/Windows) and Android, shared Rust audio engine with USB DAC
      bit-perfect output"
- [ ] Confirm GitHub detects the license as GPL-3.0 in both repositories
      after the `GPL-3.0-or-later` wording change (the `LICENSE` file text
      itself is unchanged).

## Documentation and assets

- [x] Replace the screenshot files shared between the two repositories with
      per-client screenshots (web console management pages for BANKSAL under
      `web/` on the orphan `media` branch, desktop/Android for Banksal
      Player) and restore specific captions in both READMEs.
- [x] Update `pkgver` in `packaging/PKGBUILD` to match the BANKSAL release
      version (`1.0.0`, `pkgrel=1`), since both `makepkg` and `./run.sh` read
      `pkgver` to stamp `console.Version`; `release.yml` also verifies the built
      binary reports the expected version via `banksal version`.
- [x] Cut the BANKSAL `CHANGELOG.md` `[Unreleased]` section into a dated
      `1.0.0` release entry ready for tagging.
- [x] Align Banksal Player `Cargo.toml`, `android/app/build.gradle.kts`
      (`appVersionName = "1.0.0"`, `appVersionCode = 21000099`),
      `beta-preview.yml` default, and `CHANGELOG.md` for `1.0.0`.
- [ ] Promote Banksal Player `beta` to `main` only after the release build
      is verified on physical devices, then tag `v1.0.0` on `main` in both
      repositories.

## Build and packaging

- [x] macOS is not a supported Banksal Player target; keep it out of
      `beta-preview.yml`, `release.yml`, and the documentation.
- [ ] For a real Arch package release, replace `sha256sums=('SKIP')` in
      `packaging/PKGBUILD` with the tarball checksum.
- [x] Enforce permanent keystore signing and `ANDROID_RELEASE_CERT_SHA256`
      verification in Banksal Player `release.yml` (ephemeral keystores and
      `CN=Android Debug` are rejected).
