#!/usr/bin/env bash
# perf-compare-build.sh: build the four engines' two-seat drivers for the
# cross-engine comparison into one directory, with a manifest.
#
#   perf-compare-build.sh --out BIN --gaussian DIR [--third-party DIR [--third-party-lto]]
#
# - gorge and dirac: this checkout's cmd/enginebench and dirac/cmd/dpod
#   (go build -trimpath). A checkout that predates them gets DIR/tools/xengine/gorge-side/files/
#   copies of internal/xcanon/ and the canonical driver files; one that has them builds its own.
#   The corpus must be in place first
#   (make fetch-cards compile-cards dirac-tables).
# - gaussian: DIR's crates/gx-bench/examples/xengine.rs, release profile (fat
#   LTO, one codegen unit), after tools/cards/fetch.sh links its card release.
# - third party (optional; quarantine box only): DIR is a checkout of its repository
#   (cloned at THIRD_PARTY_REV when absent). The adapter sources
#   (DIR_GAUSSIAN/tools/xengine/third-party/{xengine,canon_glue,canon_map}.rs) and
#   gaussian's crates/gx-oracle/src/{canon,trace}.rs (plus canon/*.rs) are copied in
#   as an example of its bench crate and built with its own release profile;
#   --third-party-lto adds a fat-LTO, one-codegen-unit second binary.
#
# Writes BIN/{enginebench,dpod,gaussian-xengine,third-party-xengine},
# BIN/manifest.json (commits, toolchains, profiles, sha256, build seconds) and
# BIN/env.sh (GORGE_CARDS, GX_ORACLE_DIR). Cargo runs at nice 19 with
# CARGO_BUILD_JOBS (default: all cores). Never writes under /tmp.

set -euo pipefail

REPO=$(cd "$(dirname "$0")/.." && pwd)
THIRD_PARTY_REV=${THIRD_PARTY_REV:-bf480c7c269f840d7e98f2c9ee647dfc342c0f83}
RUST_TOOLCHAIN=${RUST_TOOLCHAIN:-1.98.0}
export CARGO_BUILD_JOBS=${CARGO_BUILD_JOBS:-$(nproc)}
export PATH="$HOME/.cargo/bin:/usr/local/go/bin:$PATH"

die() {
	printf 'perf-compare-build: %s\n' "$*" >&2
	exit 1
}

# The third-party engine is named only at run time: THIRD_PARTY_URL, THIRD_PARTY_PKG (the bench
# package) and THIRD_PARTY_CRATE (the engine crate) come from the environment, or from
# tools/xengine/third-party/local.env in the gaussian checkout (sourced, never tracked).
load_third_party_env() {
	local f="$1/tools/xengine/third-party/local.env" v
	local -A kept=()
	for v in THIRD_PARTY_URL THIRD_PARTY_PKG THIRD_PARTY_CRATE; do
		[[ -z "${!v:-}" ]] || kept[$v]=${!v}
	done
	if [[ -f "$f" ]]; then
		# shellcheck source=/dev/null
		source "$f"
	fi
	for v in "${!kept[@]}"; do printf -v "$v" '%s' "${kept[$v]}"; done
	for v in THIRD_PARTY_URL THIRD_PARTY_PKG THIRD_PARTY_CRATE; do
		if [[ -z "${!v:-}" ]]; then
			printf 'perf-compare-build: %s is not set (environment or tools/xengine/third-party/local.env)\\n' "$v" >&2
			exit 2
		fi
	done
}

out="" gx="" tp="" lto=0
while [[ $# -gt 0 ]]; do
	case "$1" in
		--out) out=$2; shift 2 ;;
		--gaussian) gx=$2; shift 2 ;;
		--third-party) tp=$2; shift 2 ;;
		--third-party-lto) lto=1; shift ;;
		*) die "unknown argument: $1" ;;
	esac
done
[[ -n "$out" && -n "$gx" ]] || die "usage: --out BIN --gaussian DIR [--third-party DIR [--third-party-lto]]"
if [[ "$lto" == 1 && -z "$tp" ]]; then
	die "--third-party-lto requires --third-party DIR"
fi
out=$(realpath -m "$out")
case "$out" in /tmp|/tmp/*) die "--out must never be under /tmp" ;; esac
gx=$(realpath "$gx")
if [[ -n "$tp" ]]; then
	load_third_party_env "$gx"
	tp=$(realpath -m "$tp")
fi
[[ -d "$REPO/.cards/cardsfolder" ]] || die "gorge corpus missing: make fetch-cards compile-cards dirac-tables"
[[ -f "$gx/crates/gx-bench/examples/xengine.rs" ]] || die "$gx is not a gaussian checkout with the comparison driver"
[[ -f "$gx/crates/gx-oracle/src/canon.rs" && -f "$gx/crates/gx-oracle/src/trace.rs" ]] || die "$gx lacks crates/gx-oracle/src/{canon,trace}.rs"
command -v go >/dev/null || die "go not found"
command -v cargo >/dev/null || die "cargo not found (rustup)"
mkdir -p "$out"
times="$out/build-times.tsv"
: > "$times"

# A COMMIT file (the runbook's archives carry one) wins over git, since an
# extracted archive may sit inside some other repository.
commit_of() {
	if [[ -s "$1/COMMIT" ]]; then
		cat "$1/COMMIT"
	else
		git -C "$1" rev-parse HEAD 2>/dev/null || printf 'unknown\n'
	fi
}

timed() {
	local name=$1
	shift
	local t0=$SECONDS
	"$@"
	printf '%s\t%s\n' "$name" "$((SECONDS - t0))" >> "$times"
}

stage_gorge_files() {
	local gfiles="$gx/tools/xengine/gorge-side/files"
	[[ -d "$gfiles" ]] || return 0
	if [[ -d "$gfiles/internal/xcanon" && ! -f "$REPO/internal/xcanon/xcanon.go" ]]; then
		mkdir -p "$REPO/internal/xcanon"
		cp "$gfiles"/internal/xcanon/*.go "$REPO/internal/xcanon/"
	fi
	if [[ -d "$gfiles/cmd/enginebench" && ! -f "$REPO/cmd/enginebench/canon.go" ]]; then
		cp "$gfiles"/cmd/enginebench/*.go "$REPO/cmd/enginebench/"
	fi
	if [[ -d "$gfiles/dirac/cmd/dpod" && ! -f "$REPO/dirac/cmd/dpod/canon.go" ]]; then
		cp "$gfiles"/dirac/cmd/dpod/*.go "$REPO/dirac/cmd/dpod/"
	fi
}

build_gorge() {
	stage_gorge_files
	(cd "$REPO" && go build -trimpath -o "$out/enginebench" ./cmd/enginebench && go build -trimpath -o "$out/dpod" ./dirac/cmd/dpod)
}

build_gaussian() {
	(cd "$gx" && tools/cards/fetch.sh >/dev/null &&
		nice -n 19 cargo build --release --locked -p gx-bench --example xengine &&
		cp target/release/examples/xengine "$out/gaussian-xengine")
}

build_third_party() {
	if [[ ! -d "$tp/.git" ]]; then
		mkdir -p "$tp"
		git -C "$tp" init -q
		git -C "$tp" remote add origin "$THIRD_PARTY_URL"
		git -C "$tp" fetch -q --depth 1 origin "$THIRD_PARTY_REV"
		git -C "$tp" checkout -q FETCH_HEAD
	fi
	[[ "$(git -C "$tp" rev-parse HEAD)" == "$THIRD_PARTY_REV" ]] || die "third-party checkout is not at $THIRD_PARTY_REV"
	local tp_src="$gx/tools/xengine/third-party"
	local oracle_src="$gx/crates/gx-oracle/src"
	local ex_dir="$tp/crates/$THIRD_PARTY_PKG/examples"
	mkdir -p "$ex_dir/canon"
	local f
	for f in xengine.rs canon_glue.rs; do
		sed "s/third_party_engine/$THIRD_PARTY_CRATE/" "$tp_src/$f" >"$ex_dir/$f"
		[[ "$(grep -o -F -e "$THIRD_PARTY_CRATE" "$ex_dir/$f" | wc -l)" -eq 1 ]] || {
			printf 'perf-compare-build: %s must name the engine crate exactly once\n' "$f" >&2
			exit 2
		}
	done
	cp "$tp_src/canon_map.rs" "$ex_dir/canon_map.rs"
	cp "$oracle_src/canon.rs" "$oracle_src/trace.rs" "$ex_dir/"
	cp "$oracle_src"/canon/*.rs "$ex_dir/canon/"
	# Its cards crate overflows rustc's default stack in LLVM; a larger one is needed.
	(cd "$tp" && CARGO_HOME="$tp.cargo-home" RUST_MIN_STACK=536870912 \
		nice -n 19 cargo "+$RUST_TOOLCHAIN" build --release --locked -p "$THIRD_PARTY_PKG" --example xengine &&
		cp target/release/examples/xengine "$out/third-party-xengine")
	if [[ "$lto" == 1 ]]; then
		(cd "$tp" && CARGO_HOME="$tp.cargo-home" RUST_MIN_STACK=536870912 CARGO_TARGET_DIR="$tp/target-lto" \
			CARGO_PROFILE_RELEASE_LTO=fat CARGO_PROFILE_RELEASE_CODEGEN_UNITS=1 \
			nice -n 19 cargo "+$RUST_TOOLCHAIN" build --release --locked -p "$THIRD_PARTY_PKG" --example xengine &&
			cp target-lto/release/examples/xengine "$out/third-party-lto-xengine")
	fi
}

timed gorge build_gorge
timed gaussian build_gaussian
tp_rev=""
tp_rust=""
if [[ -n "$tp" ]]; then
	timed third-party build_third_party
	tp_rev=$(git -C "$tp" rev-parse HEAD)
	tp_rust=$(rustc "+$RUST_TOOLCHAIN" --version)
else
	printf 'perf-compare-build: --third-party omitted; skipping third-party driver (quarantine box only)\n'
fi

cat > "$out/env.sh" <<EOF
export GORGE_CARDS=$REPO/.cards
export GX_ORACLE_DIR=$(readlink -f "$gx/.cards/oracle-grammar")
export GX_GAUSSIAN_DIR=$gx
EOF

python3 -I - "$out" "$(commit_of "$REPO")" "$(commit_of "$gx")" "$tp_rev" \
	"$(go version)" "$(cd "$gx" && rustc --version)" "$tp_rust" "$lto" <<'PY'
import hashlib, json, os, sys
out, gorge, gx, tp, gov, gxrust, tprust, lto = sys.argv[1:9]
def sha(p):
    return hashlib.sha256(open(p, "rb").read()).hexdigest()
secs = dict(l.rstrip("\n").split("\t") for l in open(os.path.join(out, "build-times.tsv")))
eng = {
    "gorge": {"bin": "enginebench", "commit": gorge, "toolchain": gov, "profile": "go build -trimpath", "build_s": secs.get("gorge")},
    "dirac": {"bin": "dpod", "commit": gorge, "toolchain": gov, "profile": "go build -trimpath", "build_s": secs.get("gorge")},
    "gaussian": {"bin": "gaussian-xengine", "commit": gx, "toolchain": gxrust, "profile": "release: fat LTO, 1 codegen unit", "build_s": secs.get("gaussian")},
}
if tp:
    eng["third-party"] = {"bin": "third-party-xengine", "commit": tp, "toolchain": tprust, "profile": "release: its own (no LTO, 16 codegen units)", "build_s": secs.get("third-party")}
    if lto == "1":
        eng["third-party-lto"] = dict(eng["third-party"], bin="third-party-lto-xengine", profile="release + fat LTO, 1 codegen unit")
for e in eng.values():
    p = os.path.join(out, e["bin"])
    e["sha256"] = sha(p)
    e["bytes"] = os.path.getsize(p)
json.dump({"engines": eng}, open(os.path.join(out, "manifest.json"), "w"), indent=1)
print(json.dumps({k: (v["bin"], v["build_s"]) for k, v in eng.items()}))
PY
printf 'perf-compare-build: binaries in %s (source %s/env.sh before running)\n' "$out" "$out"
