#!/usr/bin/env bash
set -euo pipefail
command -v go >/dev/null || { echo "Go ausente" >&2; exit 1; }
command -v gofmt >/dev/null || { echo "gofmt ausente" >&2; exit 1; }
formatar=$(gofmt -l .)
if [[ -n "$formatar" ]]; then
    printf 'Arquivos fora do padrão gofmt:\n%s\n' "$formatar" >&2
    exit 1
fi
exec go vet ./...
