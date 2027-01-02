# Kuda Distribution Packaging

This directory contains checked-in distribution manifests for Kuda `v0.25.0`
and templates used by the pure-Kuda packager at `scripts/package_dist.kd`.

## Contents

- `homebrew/kuda.rb` — Homebrew formula for macOS ARM64 and Linux (`amd64`, `arm64`)
- `winget/M31Labs.Kuda*.yaml` — WinGet 1.6 manifests for Windows `x64`
- `debian/control.tmpl` — Debian control file template (`{{VERSION}}`, `{{ARCH}}`)
- `docker/Dockerfile.scratch` — Minimal `FROM scratch` container image for the static Linux binary

## Generating Release Artifacts (Pure Kuda)

Given a directory containing the four release tarballs, `kuda-selfhost-windows-amd64.zip`, and `SHA256SUMS`:

```sh
kuda run scripts/package_dist.kd -- --version 0.26.1 --dist dist --out dist-packages
```

To self-test `.deb` generation, manifest rendering, and editor configuration
checks against a local `kuda` binary (requires `dpkg-deb` on `PATH`):

```sh
kuda run scripts/package_dist.kd -- --verify /path/to/kuda /tmp/kuda-dist-verify
```

The packager verifies every tarball's and the Windows `.zip`'s SHA-256 against
`SHA256SUMS` (falling back to `kuda-selfhost-windows-amd64.zip.sha256` if not
listed in `SHA256SUMS`) before unpacking, extracts only
`kuda-selfhost-linux-<arch>/bin/kuda` via `std.flate` and `std.tar`, and writes
deterministic Debian `.deb` archives (`ar` + POSIX `ustar` + RFC 1952 gzip
using RFC 1951 stored blocks) plus rendered Homebrew and WinGet manifests.

## Install Guides

### Debian / Ubuntu (`.deb`)

```sh
sudo dpkg -i kuda_0.26.1_amd64.deb   # or kuda_0.26.1_arm64.deb
kuda version
```

### Homebrew

Current Homebrew disables installing formulae directly from filesystem paths
(`HOMEBREW_FORBID_PACKAGES_FROM_PATHS`). Publish `packaging/homebrew/kuda.rb` to
a tap repository (for example, `odvcencio/homebrew-kuda`) and install from the
tap:

```sh
brew tap odvcencio/kuda
brew install odvcencio/kuda/kuda
kuda version
```

### WinGet

The manifests in `packaging/winget/` follow WinGet schema `1.6.0` with
`InstallerType: zip` and `NestedInstallerType: portable`, pointing at
`kuda-selfhost-windows-amd64.zip` and nested executable
`kuda-selfhost-windows-amd64\bin\kuda.exe`.

> **Note:** `v0.25.0` does not publish `kuda-selfhost-windows-amd64.zip`; WinGet
> `.zip` installation begins with **`v0.26.0`**. The checked-in `v0.25.0`
> installer manifest holds a zero placeholder `InstallerSha256` and is replaced
> with the real `.zip` digest when `scripts/package_dist.kd` runs against a
> release directory containing `kuda-selfhost-windows-amd64.zip`.

### Docker (`FROM scratch`)

Extract a Linux release tarball and build using that directory as the Docker
context so `bin/kuda` is present:

```sh
tar -xzf kuda-selfhost-linux-amd64.tar.gz
docker build -f packaging/docker/Dockerfile.scratch -t kuda:0.25.0 kuda-selfhost-linux-amd64
docker run --rm kuda:0.25.0 version
```

The image contains only `/usr/bin/kuda` (no shell, libc, `/tmp`, or CA
certificates) and runs as `65534:65534`. Because `kuda run` writes temporary
executables under `/tmp` (and Docker defaults `--tmpfs` to `noexec`), mount a
writable, executable tmpfs when running programs inside the container:

```sh
docker run --rm --tmpfs /tmp:rw,exec,nosuid,nodev,mode=1777 \
  -v "$PWD/examples:/src:ro" kuda:0.25.0 run /src/hello_cell.kd
```
