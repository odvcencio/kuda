#!/bin/sh
set -eu
export LC_ALL=C TZ=UTC0
umask 022
unset TAR_OPTIONS GZIP

fail() {
    printf '%s\n' "$*" >&2
    exit 1
}

usage() {
    fail "usage: $0 --seed DIR --blob FILE --src DIR --out FILE [--pkg FILE] [--version VER]"
}

seed='' blob='' src='' out='' pkg='' version=''
while [ "$#" -gt 0 ]; do
    [ "$#" -ge 2 ] || usage
    [ -n "$2" ] || usage
    case $1 in
        --seed) seed=$2 ;;
        --blob) blob=$2 ;;
        --src) src=$2 ;;
        --out) out=$2 ;;
        --pkg) pkg=$2 ;;
        --version) version=$2 ;;
        *) usage ;;
    esac
    shift 2
done
for arg in "$seed" "$blob" "$src" "$out"; do
    [ -n "$arg" ] || usage
done
case $version in *[!A-Za-z0-9._+-]*) fail "invalid version" ;; esac
bootstrap=$(dirname "$0")/bootstrap_zero_go.sh
[ -d "$seed" ] || fail "missing seed: $seed"
[ -r "$seed" ] || fail "cannot read seed: $seed"
for file in "$seed"/* "$seed"/.[!.]* "$seed"/..?*; do
    [ -e "$file" ] || [ -L "$file" ] || continue
    if [ ! -f "$file" ] || [ -L "$file" ]; then fail "invalid seed file: $file"; fi
    case ${file##*/} in
        kuda.gtsv3raw|kudac_common.h|unit_[0123456].c|seed_sha256.txt) ;;
        *) fail "unexpected seed file: $file" ;;
    esac
done

tmp=$(mktemp -d "${TMPDIR:-/tmp}/kuda-dist.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
top=kuda-stage0-src
root=$tmp/$top
mkdir "$root" "$root/stage0" "$root/kudac" "$root/scripts"

copy_source() {
    [ -f "$1" ] || fail "missing source: $1"
    cat < "$1" > "$2"
}

copy_source "$blob" "$root/kuda.gtsv3raw"
copy_source "$seed/seed_sha256.txt" "$root/stage0/seed_sha256.txt"
for name in kudac_common.h unit_0.c unit_1.c unit_2.c unit_3.c unit_4.c unit_5.c unit_6.c; do
    copy_source "$seed/$name" "$root/stage0/$name"
done
# Compare against the complete set of nine staged hashes. Never interpret
# paths from the input manifest, even if a record is duplicated or malformed.
(
    cd "$root/stage0"
    sha256sum kudac_common.h unit_*.c
    cd ..
    sha256sum kuda.gtsv3raw
) > "$tmp/actual"
sort "$tmp/actual" > "$tmp/expected"
sort "$root/stage0/seed_sha256.txt" > "$tmp/supplied"
cmp -s "$tmp/expected" "$tmp/supplied" || fail "seed SHA-256 mismatch or invalid manifest"
if [ -f "$seed/kuda.gtsv3raw" ]; then
    cmp -s "$seed/kuda.gtsv3raw" "$root/kuda.gtsv3raw" || fail "seed blob mismatch"
fi

for module in gtsv3 ast sema ir lower emit_c23 main; do
    copy_source "$src/$module.kd" "$root/kudac/$module.kd"
done
pkg_arg=''
if [ -n "$pkg" ]; then
    copy_source "$pkg" "$root/kudac/pkg.kd"
    pkg_arg=' --pkg kudac/pkg.kd'
fi
copy_source "$bootstrap" "$root/scripts/bootstrap_zero_go.sh"
chmod 0755 "$root/scripts/bootstrap_zero_go.sh"
cat > "$root/BUILD.txt" <<BUILD
Kuda stage 0${version:+ $version}

Use a POSIX shell, sha256sum and one C23 compiler. No Go toolchain is needed.
Run these commands from the extracted directory. Set cc to ftlc, gcc or clang.

    sha256sum -c SHA256SUMS
    cc=ftlc
    scripts/bootstrap_zero_go.sh --seed stage0 --blob kuda.gtsv3raw --src kudac --out build --cc "\$cc"$pkg_arg

For older GCC or Clang, append --cflags '-std=gnu2x -include stdalign.h'.
Use a fresh output directory for each build. The script compares stages 2
and 3 and writes build/kudac_s3 and build/stage3_sha256.txt.
BUILD

(
    cd "$root"
    find . -type f -print > ../files
    sort ../files > ../sorted
    while IFS= read -r file; do
        case $file in *.o|*.a|*.so|*.gch|*.pch) fail "unexpected build product: $file" ;; esac
        magic=$(od -An -N4 -tx1 "$file")
        [ "$(printf '%s' "$magic" | tr -d '[:space:]')" != 7f454c46 ] || fail "ELF file: $file"
        sha256sum "${file#./}"
    done < ../sorted > SHA256SUMS
    cd ..
    if tar --version 2>/dev/null | grep -q 'GNU tar'; then
        tar --sort=name --mtime='UTC 2026-01-01' --owner=0 --group=0 --numeric-owner \
            -cf release.tar "$top"
    else
        # Supply a sorted list of regular files to avoid recursive tar ordering.
        find "$top" -type f -print > files
        sort files > sorted
        set --
        while IFS= read -r file; do
            touch -t 202601010000 "$file"
            set -- "$@" "$file"
        done < sorted
        if tar --version 2>/dev/null | grep -q bsdtar; then
            tar --format ustar --uid 0 --gid 0 --numeric-owner -cf release.tar "$@"
        else
            tar -cf release.tar "$@"
        fi
    fi
)
gzip -n -c "$tmp/release.tar" > "$out"
