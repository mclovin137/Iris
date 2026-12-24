#!/usr/bin/env bash
# Vulnerabilidades conhecidas que o código alcança. Versão fixa; a rede é necessária.
set -euo pipefail
command -v go >/dev/null || { echo "Go ausente" >&2; exit 1; }
exec go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
