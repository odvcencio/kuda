#!/bin/sh
set -eu
# Split the caller's whitespace-separated flags without expanding wildcards.
set -f

fail() {
    printf '%s\n' "$*" >&2
    exit 1
}

usage() {
    fail "usage: $0 --seed DIR --blob FILE --src DIR --out DIR --cc COMPILER [--pkg FILE] [--cflags FLAGS]"
}

seed='' blob='' src='' out='' cc='' pkg='' cflags=''
while [ "$#" -gt 0 ]; do
    [ "$#" -ge 2 ] || usage
    case $1 in
        --seed) seed=$2 ;;
        --blob) blob=$2 ;;
        --src) src=$2 ;;
        --out) out=$2 ;;
        --cc) cc=$2 ;;
        --pkg) pkg=$2; [ -n "$pkg" ] || usage ;;
        --cflags) cflags=$2 ;;
        *) usage ;;
    esac
    shift 2
done
for arg in "$seed" "$blob" "$src" "$out" "$cc"; do
    [ -n "$arg" ] || usage
done
command -v sha256sum >/dev/null 2>&1 || fail "sha256sum required"
case ${cc##*/} in
    go) fail "invalid C compiler" ;;
    ftlc|ftlc-*) cache_flag=--cache=off ;;
    *) cache_flag= ;;
esac

digest() {
    [ -f "$1" ] || fail "missing file: $1"
    hash_line=$(sha256sum < "$1") || fail "cannot hash $1"
    printf '%s\n' "${hash_line%% *}"
}

# Only accept the nine expected basenames. Bind the blob record to the
# actual --blob argument even when it lives outside the seed directory.
manifest=$seed/seed_sha256.txt
[ -f "$manifest" ] || fail "missing seed manifest: $manifest"
seen=' '
while IFS= read -r line || [ -n "$line" ]; do
    expected=${line%% *}
    name=${line#*  }
    [ "$line" = "$expected  $name" ] || fail "invalid seed record: $line"
    case $name in
        kuda.gtsv3raw) file=$blob ;;
        kudac_common.h|unit_[0123456].c) file=$seed/$name ;;
        *) fail "unexpected seed file: $name" ;;
    esac
    case $seen in *" $name "*) fail "duplicate seed record: $name" ;; esac
    seen="$seen$name "
    actual=$(digest "$file")
    [ "$actual" = "$expected" ] ||
        fail "seed SHA-256 mismatch: $name expected=$expected actual=$actual"
done < "$manifest"
units='0 1 2 3 4 5 6'
files='kudac_common.h'
for i in $units; do files="$files unit_$i.c"; done
for name in kuda.gtsv3raw $files; do
    case $seen in *" $name "*) ;; *) fail "missing seed record: $name" ;; esac
done

# A compiler can prefer a precompiled header over the checked source.
for suffix in gch pch; do
    [ ! -e "$seed/kudac_common.h.$suffix" ] || fail "unexpected precompiled header in seed"
done
for module in gtsv3 ast sema ir lower emit_c23 main; do
    [ -f "$src/$module.kd" ] || fail "missing source: $src/$module.kd"
done
if [ -n "$pkg" ]; then [ -f "$pkg" ] || fail "missing source: $pkg"; fi
command -v "$cc" >/dev/null 2>&1 || fail "compiler unavailable: $cc"

# Replace the dialect flag outright. Older drivers reject an unknown
# -std option even if a recognized option follows it.
std=-std=gnu23
for flag in $cflags; do
    case $flag in -std=*) std= ;; esac
done

build_stage() {
    dir=$1
    obj=$out/s${2}_obj
    bin=$out/kudac_s$2
    mkdir "$obj"
    set --
    for i in $units; do
        # shellcheck disable=SC2086
        "$cc" $std -O3 -Wall -Wextra -Werror $cache_flag $cflags \
            "-I$dir" -c "$dir/unit_$i.c" -o "$obj/unit_$i.o"
        set -- "$@" "$obj/unit_$i.o"
    done
    "$cc" -O3 ${cache_flag:+"$cache_flag"} "$@" -o "$bin"
}

emit_stage() {
    mkdir "$2"
    for selector in h $units; do
        case $selector in
            h) name=kudac_common.h ;;
            *) name=unit_$selector.c ;;
        esac
        "$1" --unit "$blob" "$2/$name" "$selector" \
            "$src/gtsv3.kd" "$src/ast.kd" "$src/sema.kd" "$src/ir.kd" \
            "$src/lower.kd" "$src/emit_c23.kd" "$src/main.kd"
    done
}

mkdir -p "$out"
build_stage "$seed" 1
emit_stage "$out/kudac_s1" "$out/stage2"
build_stage "$out/stage2" 2
emit_stage "$out/kudac_s2" "$out/stage3"
build_stage "$out/stage3" 3

records=
for name in $files; do
    s2=$(digest "$out/stage2/$name")
    s3=$(digest "$out/stage3/$name")
    [ "$s2" = "$s3" ] || fail "SHA-256 mismatch: $name stage2=$s2 stage3=$s3"
    records="$records$s3  $name
"
done
if [ -n "$pkg" ]; then
    "$out/kudac_s3" --named "$pkg" "$out/pkg_by_s3.c" "$blob"
    pkg_hash=$(digest "$out/pkg_by_s3.c")
    records="$records$pkg_hash  pkg_by_s3.c
"
fi
printf '%s' "$records" > "$out/stage3_sha256.txt"

size1=$(wc -c < "$out/kudac_s1")
size2=$(wc -c < "$out/kudac_s2")
size3=$(wc -c < "$out/kudac_s3")
printf 'ZERO_GO_BOOTSTRAP_OK cc=%s s1=%dB s2=%dB s3=%dB\n' "$cc" "$size1" "$size2" "$size3"
