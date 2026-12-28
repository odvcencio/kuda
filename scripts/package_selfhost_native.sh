#!/usr/bin/env bash
# Produce a local Linux/amd64 bundle from a trusted standalone Kuda ELF.
set -euo pipefail
export LC_ALL=C TZ=UTC
unset TAR_OPTIONS GZIP
umask 022
if [[ $# -lt 1 || $# -gt 2 ]]; then
    echo "usage: $0 compiler-elf [output-directory]" >&2
    exit 2
fi
seed=$(realpath "$1")
dest=$(realpath -m "${2:-dist}")
cd "$(dirname "$0")/.."
if [[ -n $(git status --porcelain) ]]; then
    echo 'commit the inputs before packaging' >&2
    exit 1
fi
revision=$(git rev-parse --verify HEAD)
epoch=$(git log -1 --format=%ct)
name=kuda-selfhost-linux-amd64
mkdir -p "$dest"
for path in "$dest/$name" "$dest/$name.tar.gz" "$dest/$name.tar.gz.sha256"; do
    if [[ -e $path || -L $path ]]; then echo "$path exists" >&2; exit 1; fi
done
work=$(mktemp -d "${TMPDIR:-/tmp}/kuda-standalone.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
scripts/selfhost_native.sh "$seed" "$work/check"
src=kudac/standalone
root="$work/$name"
install -Dm755 "$work/check/four/kuda" "$root/bin/kuda"
install -Dm755 scripts/selfhost_native.sh "$root/scripts/selfhost_native.sh"
install -m644 LICENSE "$src/README.md" "$root"
printf '%s\n' "$revision" > "$root/REVISION"
for f in "$src"/*.kd "$src/native.libs" "$src/testdata/runtime.kd"; do
    install -Dm644 "$f" "$root/$f"
done
while read -r f; do
    install -Dm644 "$f" "$root/$f"
done < "$src/native.libs"
(
    cd "$root"
    find . -type f -print0 | sort -z | xargs -0 sha256sum > "$work/SHA256SUMS"
    mv "$work/SHA256SUMS" .
    env -i PATH='' ./bin/kuda build --bundle kudac/standalone/native.libs \
        -o "$work/rebuilt" kudac/standalone
    cmp "$work/rebuilt" bin/kuda
)
tar --sort=name --mtime="@$epoch" --owner=0 --group=0 --numeric-owner \
    -C "$work" -cf - "$name" | gzip -n > "$work/$name.tar.gz"
mv "$root" "$work/$name.tar.gz" "$dest/"
(cd "$dest"; sha256sum "$name.tar.gz" | tee "$name.tar.gz.sha256")
