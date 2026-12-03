#!/usr/bin/env bash
# Regenerate the tapguard and egress eBPF object files and Go bindings.
#
# Needs clang, llvm and the libbpf and Linux UAPI headers (Debian packages
# clang, llvm, libbpf-dev and linux-libc-dev).
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

BPF_INCLUDE="/usr/include/$(gcc -dumpmachine)"
export BPF_INCLUDE

cd "${REPO_ROOT}/infrastructure/network/tapguard"
go generate ./...
