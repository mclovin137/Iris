#!/usr/bin/env bash
# Fronteiras dos pacotes: cada um só importa o que a tabela permite (docs/arquitetura.md).
set -euo pipefail
command -v go >/dev/null || { echo "Go ausente" >&2; exit 1; }
raiz=$(go list -m)
declare -A pode=(
    [perfil]="" [resiliencia]="" [mascara]="" [custo]="" [cache]=""
    [rota]="perfil" [registro]="custo" [acesso]="perfil"
    [provedor]="custo perfil" [provedor/falso]=""
    [proxy]="acesso cache custo mascara perfil provedor registro resiliencia rota"
    [banco]="acesso job registro" [banco/bancoteste]="banco registro"
    [job]="acesso perfil proxy registro resiliencia"
    [telemetria]="registro"
    [consulta]="custo perfil provedor registro resiliencia rota"
    [ponte]="consulta"
    [api]="acesso consulta job proxy registro telemetria"
)
erros=0
while read -r pacote importados; do
    nome=${pacote#"$raiz/internal/"}
    if [[ -z "${pode[$nome]+x}" ]]; then
        echo "pacote sem regra: $nome" >&2; erros=1; continue
    fi
    for i in $importados; do
        [[ "$i" == "$raiz/"* ]] || continue
        dep=${i#"$raiz/internal/"}
        [[ " ${pode[$nome]} " == *" $dep "* ]] || { echo "$nome não pode importar $dep" >&2; erros=1; }
    done
done < <(go list -f '{{.ImportPath}} {{join .Imports " "}}' ./internal/...)
# A decisão de rota é pura: sem rede, disco nem ambiente.
if go list -f '{{join .Deps "\n"}}' ./internal/rota | grep -qxE 'net/http'; then
    echo "rota não pode depender de rede" >&2; erros=1
fi
# Camadas (docs/padrao-backend.md). SQL só no DAO: o driver do PostgreSQL só entra em banco.
while read -r pacote importados; do
    nome=${pacote#"$raiz/"}
    [[ "$nome" == internal/banco || "$nome" == internal/banco/* ]] && continue
    if [[ " $importados " =~ \ (github.com/jackc/[^ ]*|database/sql)\  ]]; then
        echo "$nome fala com o banco fora do DAO: ${BASH_REMATCH[1]}" >&2; erros=1
    fi
    # HTTP só na borda (api, ponte) e nas integrações.
    case "$nome" in
        internal/api|internal/ponte|internal/provedor|internal/provedor/falso|internal/job|internal/telemetria|cmd/*|painel|testes/*) continue ;;
    esac
    if [[ " $importados " == *" net/http "* ]]; then echo "$nome não pode usar net/http" >&2; erros=1; fi
done < <(go list -f '{{.ImportPath}} {{join .Imports " "}}' ./...)
[[ $erros -eq 0 ]] && echo "fronteiras respeitadas"
exit $erros
