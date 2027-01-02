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
- [ ] Update `pkgver` in `packaging/PKGBUILD` to match the BANKSAL release
      version (and reset `pkgrel=1` for the new upstream version), since both
      `makepkg` and `./run.sh` read `pkgver` to stamp `console.Version`; verify
      the built binary reports the expected version via `banksal version`.
- [ ] Cut the BANKSAL `CHANGELOG.md` `[Unreleased]` section into a dated
      release entry and tag it.
- [ ] Decide the Banksal Player release version and align
      `Cargo.toml`, `android/app/build.gradle.kts`, and the
      `beta-preview.yml` default before tagging; add the dated entry to its
      `CHANGELOG.md`.
- [ ] Promote Banksal Player `beta` to `main` only after the release build
      is verified on physical devices.

## Build and packaging

- [ ] macOS is not a supported Banksal Player target; keep it out of
      `beta-preview.yml` and the documentation.
- [ ] For a real Arch package release, replace `sha256sums=('SKIP')` in
      `packaging/PKGBUILD` with the tarball checksum.
- [ ] Verify the Android release APK is signed with the permanent keystore
      secret, not the ephemeral fallback in the workflow.
