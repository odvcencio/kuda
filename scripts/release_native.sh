#!/usr/bin/env bash
# Build on Linux. Only the release builder needs Go and the archive tools.
set -euo pipefail
export LC_ALL=C TZ=UTC GOWORK=off CGO_ENABLED=0
unset TAR_OPTIONS GZIP
umask 022
cd "$(dirname "$0")/.."
die() { echo "kuda release: $*" >&2; exit 1; }
[[ $# -le 1 ]] || die "usage: $0 [output-directory]"
dest=${1:-dist}
[[ -z $(git status --porcelain) ]] || die "commit the inputs before packaging a release"
revision=$(git rev-parse --verify HEAD)
epoch=$(git log -1 --format=%ct)
version=$(sed -n 's/^const kudaVersion = "\([0-9.]*\)"$/\1/p' cmd/kuda/main.go)
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "could not determine the Kuda version"
[[ $(go env GOHOSTOS) == linux ]] || die "use a Linux release builder"
host=$(go env GOHOSTARCH)
case "$host" in amd64|arm64) ;; *) die "expected amd64 or arm64 builder" ;; esac

work=$(mktemp -d "${TMPDIR:-/tmp}/kuda-release.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$dest" "$work/check" "$work/out"
export GOOS=linux GOAMD64=v1 GOARM64=v8.0
other=arm64
if [[ $host == arm64 ]]; then other=amd64; fi
host_cli="$work/kuda-v$version-linux-$host/bin/kuda"
kuda() { env -i HOME="$work/check" TMPDIR="$work/check" PATH="" "$host_cli" "$@"; }
for arch in "$host" "$other"; do
    name=kuda-v$version-linux-$arch
    root=$work/$name
    mkdir -p "$root/bin" "$root/share/kuda" "$root/examples"
    compiler=$root/bin/kuda
    GOARCH=$arch go build -mod=readonly -buildvcs=true -trimpath -tags=kuda_static \
        -ldflags="-s -w -X main.releaseRevision=$revision" -o "$compiler" ./cmd/kuda
    readelf -lhWd "$compiler" >"$work/headers"
    if grep -Eq 'INTERP|NEEDED' "$work/headers"; then die "$arch compiler needs a shared library"; fi
    case $arch in
        amd64) grep -q 'X86-64' "$work/headers" ;;
        arm64) grep -q 'AArch64' "$work/headers" ;;
    esac || die "wrong architecture for $arch"
    # The full CLI builds the Kuda-written compiler directly for both CPUs.
    # A single source stream fixes the attested input name to <stdin>.
    if [[ $arch == "$host" ]]; then
        kuda bootstrap --emit-kudac >"$work/driver.kd"
    fi
    driver="$root/bin/kudac"
    kuda build --target=native --platform="linux/$arch" --attest -o "$driver" - <"$work/driver.kd"
    kuda verify-receipt "$driver" "$driver.slsa.json" --sbom "$driver.cdx.json"
    readelf -lhWd "$driver" >"$work/driver-headers"
    if grep -Eq 'INTERP|NEEDED' "$work/driver-headers"; then die "$arch kudac needs a shared library"; fi
    case $arch in
        amd64) grep -q 'X86-64' "$work/driver-headers" ;;
        arm64) grep -q 'AArch64' "$work/driver-headers" ;;
    esac || die "wrong architecture for $arch kudac"
    printf 'version %s\nrevision %s\ntoolchain %s\n' "$version" "$revision" "$(go env GOVERSION)" >"$root/BUILD"
    cp LICENSE "$root/"
    cp docs/NATIVE.md "$root/README.md"
    git archive "$revision" -- 'stdlib/*.kd' 'x/*.kd' 'kudac/*.kd' grammar/kuda.bin |
        tar -xf - -C "$root/share/kuda"
    kuda bootstrap --emit-kudac --source "$root/share/kuda/kudac" | cmp "$work/driver.kd" -
    git archive "$revision" -- examples/hello_cell.kd examples/wc_script.kd examples/native_kernel/main.kd \
        examples/kdgrep/main.kd examples/kdgrep/kuda.toml \
        'examples/workspace_demo/*.kd' examples/workspace_demo/kuda.toml |
        tar -xf - -C "$root"
    (
        cd "$root"
        find . -type f -print0 | sort -z | xargs -0 sha256sum >"$work/manifest"
        mv "$work/manifest" SHA256SUMS
        sha256sum --quiet -c SHA256SUMS
    )
    tar --format=gnu --sort=name --mtime="@$epoch" --owner=0 --group=0 --numeric-owner \
        --mode='u+rwX,go+rX,go-w' -C "$work" -cf - "$name" | gzip -n -9 >"$work/out/$name.tar.gz"
    (
        cd "$work/out"
        sha256sum "$name.tar.gz" >"$name.tar.gz.sha256"
        sha256sum --quiet -c "$name.tar.gz.sha256"
    )
    tar -xzf "$work/out/$name.tar.gz" -C "$work/check"
    (
        cd "$work/check/$name"
        sha256sum --quiet -c SHA256SUMS
        [[ $arch == "$host" ]] || exit 0
        # No source tree, system compiler, assembler, linker or language runtime.
        host_cli="$PWD/bin/kuda"
        kudac() { env -i HOME="$work/check" TMPDIR="$work/check" PATH="" "$PWD/bin/kudac" "$@"; }
        kudac check --json examples/hello_cell.kd
        printf 'pkg answer\nfunc main() -> i32 { return 6 * 7 }\n' >"$work/check/answer.kd"
        kudac build "$work/check/answer.kd" "$work/check/answer.c"
        test -s "$work/check/answer.c" || die "empty kudac output"
        kudac targets | grep -Fx wasm32
        kudac build --target=wasm32 "$work/check/answer.kd" "$work/check/answer.wasm"
        printf '\x00asm\x01\x00\x00\x00' | cmp -n 8 - "$work/check/answer.wasm"
        kudac build --target=gopkg "$work/check/answer.kd" "$work/check/answer.go"
        grep -Fx 'package answer' "$work/check/answer.go"
        # The Kuda-written compiler must build runnable programs directly.
        # Check the unpacked driver before using the full CLI to rebuild it.
        kudac targets | grep -Fx native
        for cpu in amd64 arm64; do
            app="$work/check/pure-$cpu"
            kudac build --target=native --platform="linux/$cpu" examples/native_kernel/main.kd "$app"
            test -x "$app" || die "non-executable kudac output for $cpu"
            readelf -lhWd "$app" >"$work/kernel-headers"
            if grep -Eq 'INTERP|NEEDED' "$work/kernel-headers"; then die "$cpu program needs a shared library"; fi
        done
        env -i PATH="" "$work/check/pure-$host"
        kuda bootstrap --emit-kudac --source share/kuda/kudac |
            kuda build --target=native -o "$work/check/kudac" -
        cmp bin/kudac "$work/check/kudac"
        kuda version | grep -Fx "revision $revision"
        kuda check examples/hello_cell.kd
        kuda build --target=native --platform=all --attest -o "$work/check/apps/" examples/hello_cell.kd
        (cd "$work/check/apps" && sha256sum -c SHA256SUMS)
        app=$work/check/apps/hello_cell-linux-$host
        [[ $("$app") == $'HELLO_KUDA_TIER1_CELL\n15069632' ]] || die "native program returned unexpected output"
        kuda verify-receipt "$app" "$app.slsa.json" --sbom "$app.cdx.json"
        [[ $(kuda run --target=native --no-cache examples/workspace_demo) == $'WORKSPACE_DEMO_OK\n{"id":7,"value":42,"seq":1}' ]] || die "native package check failed"
        [[ $(kuda run --target=native examples/wc_script.kd -- BUILD) == "BUILD: 3 lines, $(wc -c <BUILD) bytes" ]] || die "file read check failed"
        [[ $(kuda run --target=native --no-cache examples/kdgrep -- revision BUILD) == "BUILD:2: revision $revision"$'\nmatches=1' ]] || die "project file search failed"
    )
done
[[ $(git rev-parse HEAD) == "$revision" && -z $(git status --porcelain) ]] || die "release inputs changed"
mv -- "$work/out/"* "$dest/"
printf 'Packaged Kuda %s (%s) for Linux amd64 and arm64 in %s\n' "$version" "$revision" "$dest"
