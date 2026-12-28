#!/usr/bin/env bash
# Host-side verifier for the standalone compiler. Each build gets a blank
# mount namespace, a read-only compiler and source files, and a new output.
set -euo pipefail
export LC_ALL=C
umask 077
ulimit -c 0
if [[ $# -lt 2 || $# -gt 3 ]]; then
    echo "usage: $0 compiler-elf new-output-directory [deltadb-directory]" >&2
    exit 2
fi
seed=$(realpath "$1")
mkdir -- "$2"
out=$(realpath "$2")
db=
if [[ $# == 3 ]]; then db=$(realpath "$3"); fi
cd "$(dirname "$0")/.."
src=kudac/standalone
audit() {
    local headers
    headers=$(readelf -hlWd "$1")
    grep -q 'X86-64' <<<"$headers"
    if grep -Eq 'INTERP|NEEDED|RWE' <<<"$headers"; then
        echo "unexpected dependency or executable writable segment in $1" >&2
        exit 1
    fi
}
box=(bwrap --die-with-parent --unshare-net --clearenv --chdir /)
libs=(--ro-bind "$PWD/$src/native.libs" /native.libs)
while read -r file; do
    [[ $file =~ ^[a-z0-9_/]+\.kd$ ]] || exit 2
    libs+=(--ro-bind "$PWD/$file" "/$file")
done < "$src/native.libs"

rebuild() {
    local exe=$1 name=$2 variant=$3 input file
    local -a mounts=() flags=()
    mkdir "$out/$name"
    for file in "$src"/*.kd; do
        input="$PWD/$file"
        if [[ $variant == edited && $file == "$src/packages.kd" ]]; then input="$out/edited.kd"; fi
        mounts+=(--ro-bind "$input" "/compiler/${file##*/}")
    done
    if [[ $variant == source ]]; then
        mounts+=("${libs[@]}")
        flags+=(--bundle /native.libs)
    fi
    "${box[@]}" --ro-bind "$exe" /kuda "${mounts[@]}" --bind "$out/$name" /out \
        /kuda build "${flags[@]}" -o /out/kuda /compiler
    audit "$out/$name/kuda"
}
audit "$seed"
rebuild "$seed" one source
rebuild "$out/one/kuda" two source
rebuild "$out/two/kuda" three source
cmp "$out/two/kuda" "$out/three/kuda"
rebuild "$out/three/kuda" four embedded
compiler="$out/four/kuda"
cmp "$out/three/kuda" "$compiler"
sha256sum "$out"/{one,two,three,four}/kuda

# Defeat a bootstrap that copies its input executable without compiling.
sed 's/kuda native bootstrap compiler/kuda changed-source probe/' "$src/packages.kd" > "$out/edited.kd"
rebuild "$compiler" changed edited
[[ $(env -i PATH='' "$out/changed/kuda" version) == 'kuda changed-source probe (linux/amd64)' ]]
if cmp -s "$out/changed/kuda" "$compiler"; then exit 1; fi
echo 'compiler source mutation verified'

mkdir "$out/test"
"${box[@]}" --ro-bind "$compiler" /kuda --bind "$out/test" /out \
    --ro-bind "$PWD/$src/testdata/runtime.kd" /probe.kd /kuda build -o /out/probe /probe.kd
env -i PATH='' "$out/test/probe" "$out/test/data"
reject() {
    printf 'pkg test\n%s\n' "$1" > "$out/reject.kd"
    if env -i PATH='' "$compiler" build -o "$out/invalid" "$out/reject.kd" 2>"$out/error"; then
        echo "accepted invalid program" >&2
        exit 1
    fi
    grep -Fq "$2" "$out/error"
    test ! -e "$out/invalid"
}
reject 'import system
func main() {}' 'private runtime module'
reject 'extern "linux" func sys();
func main() {}' 'foreign call outside Linux runtime'
reject 'func main() { fs.exists("x") }' 'missing capability'
reject 'func main() { unknown() }' 'unresolved name'
echo 'rejection tests passed'

if [[ -n $db ]]; then
    inputs=(--ro-bind "$db/kuda.toml" /db/kuda.toml)
    for dir in cmd/deltadbd storage sql raft wire vector; do
        for file in "$db/$dir"/*.kd; do
            inputs+=(--ro-bind "$file" "/db/$dir/${file##*/}")
        done
    done
    for stage in three four; do
        mkdir "$out/$stage/server"
        "${box[@]}" --ro-bind "$out/$stage/kuda" /kuda "${inputs[@]}" \
            --bind "$out/$stage/server" /out /kuda build -o /out/deltadbd /db/cmd/deltadbd
    done
    cmp "$out/three/server/deltadbd" "$out/four/server/deltadbd"
    audit "$out/four/server/deltadbd"
    sha256sum "$out/four/server/deltadbd"
fi
echo 'standalone compiler checks passed'
