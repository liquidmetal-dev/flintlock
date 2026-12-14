#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$REPO_ROOT"

if command -v quint >/dev/null 2>&1; then
  QUINT=(quint)
else
  QUINT=(mise exec "npm:@informalsystems/quint" -- quint)
fi

SPECS=(
  "specs/lifecycle/microvm_snapshot_lifecycle.qnt"
  "specs/overlay/overlay_gc.qnt"
  "specs/snapshot_store/local_store.qnt"
)

GENERATE_TRACES=false
if [[ "${1:-}" == "--generate-traces" ]]; then
  GENERATE_TRACES=true
fi

for spec in "${SPECS[@]}"; do
  echo "==> Typechecking ${spec}"
  "${QUINT[@]}" typecheck "$spec"

  echo "==> Running Quint tests for ${spec}"
  "${QUINT[@]}" test --max-samples=50 "$spec"

  echo "==> Simulating invariants for ${spec}"
  "${QUINT[@]}" run \
    --invariant=allInvariants \
    --max-samples=2000 \
    --max-steps=40 \
    --verbosity=1 \
    "$spec"

  if [[ "$GENERATE_TRACES" == "true" ]]; then
    trace_dir="$(dirname "$spec")/traces"
    mkdir -p "$trace_dir"
    rm -f "$trace_dir"/*.itf.json

    echo "==> Generating deterministic ITF traces in ${trace_dir}"
    for seed in 1 2 3; do
      "${QUINT[@]}" run \
        --invariant=allInvariants \
        --seed="0x${seed}" \
        --max-samples=1 \
        --max-steps=25 \
        --verbosity=0 \
        --out-itf="${trace_dir}/sim_${seed}.itf.json" \
        "$spec"
    done

    "${QUINT[@]}" test \
      --seed=0x1 \
      --max-samples=1 \
      --verbosity=0 \
      --out-itf="${trace_dir}/test_{test}_{seq}.itf.json" \
      "$spec"
  fi
done

echo "==> All Quint specifications verified successfully."
