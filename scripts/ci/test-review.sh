#!/usr/bin/env bash
# Testes com detector de corrida e PostgreSQL real. Sem IRIS_TESTE_BANCO, sobe um contêiner descartável.
# Falha se não houver banco: teste pulado não é teste aprovado.
set -euo pipefail
command -v go >/dev/null || { echo "Go ausente" >&2; exit 1; }
if [[ -z "${IRIS_TESTE_BANCO:-}" ]]; then
    command -v docker >/dev/null || { echo "defina IRIS_TESTE_BANCO ou instale o Docker" >&2; exit 1; }
    id=$(docker run -d --rm -e POSTGRES_HOST_AUTH_METHOD=trust -p 127.0.0.1::5432 postgres:17-alpine)
    trap 'docker rm -f "$id" >/dev/null' EXIT
    porta=$(docker port "$id" 5432/tcp | head -1 | sed 's/.*://')
    for _ in $(seq 60); do
        docker exec "$id" pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1 && break
        sleep 0.5
    done
    export IRIS_TESTE_BANCO="postgres://postgres@127.0.0.1:$porta/postgres?sslmode=disable"
fi
export IRIS_EXIGIR_BANCO=1
go test -race -count=1 -cover ./...
