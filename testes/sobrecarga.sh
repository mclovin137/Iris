#!/usr/bin/env bash
# Sobe o provedor falso e a Íris nesta máquina e mede a sobrecarga. Argumentos seguem para o medidor.
# Com IRIS_BANCO_URL, mede com PostgreSQL; sem ela, em memória.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'kill $(jobs -p) 2>/dev/null || true; wait 2>/dev/null || true; rm -rf "$tmp"' EXIT
go build -o "$tmp/iris" ./cmd/iris
go build -o "$tmp/carga" ./testes/carga
export IRIS_CONFIG="$tmp/iris.yaml" IRIS_ENDERECO=127.0.0.1:18088
sed 's/:9999/:19999/' config/demonstracao.yaml > "$IRIS_CONFIG"
if [[ -z "${IRIS_BANCO_URL:-}" ]]; then
    export IRIS_CLIENTES="$tmp/clientes.yaml"
    IRIS_CHAVE=$("$tmp/iris" chave criar -cliente "carga" -perfis suporte 2>"$tmp/saida")
    { echo "clientes:"; sed -n '/chave_hash/,/perfis/p' "$tmp/saida"; } > "$IRIS_CLIENTES"
else
    IRIS_CHAVE=$("$tmp/iris" chave criar -cliente "carga" -perfis suporte 2>/dev/null)
fi
export IRIS_CHAVE
"$tmp/iris" falso -endereco 127.0.0.1:19999 2>/dev/null &
"$tmp/iris" servir 2>"$tmp/log" &
for _ in $(seq 50); do curl -fs http://127.0.0.1:18088/pronto >/dev/null && break; sleep 0.1; done
"$tmp/carga" -direto http://127.0.0.1:19999/v1 -iris http://127.0.0.1:18088/v1 "$@"
