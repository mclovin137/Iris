# Bibliotecas e ferramentas da Íris

`go.mod` e `go.sum` são a fonte de versão.

## Runtime

| Componente | Versão | Finalidade |
| --- | --- | --- |
| Go | 1.26 em `go.mod` | O caminho do pedido usa só a biblioteca padrão |
| `github.com/jackc/pgx/v5` | 5.13.0 | PostgreSQL |
| `go.yaml.in/yaml/v3` | 3.0.6 | Configuração e tabela de preços |
| `github.com/modelcontextprotocol/go-sdk` | 1.9.1 | Servidor MCP |
| `github.com/google/jsonschema-go` | 0.4.4 | Validação do resultado dos jobs; nos testes, gera os esquemas do OpenAPI |

## Ferramentas de desenvolvimento e CI

| Ferramenta | Versão/fonte | Finalidade |
| --- | --- | --- |
| `govulncheck` | 1.11.0 em `scripts/ci/security-review.sh` | Vulnerabilidades conhecidas |
| PostgreSQL | 17 em `compose.yml` e `scripts/ci/test-review.sh` | Banco e testes de integração |
| Swagger UI | `v5.36.0` por digest em `compose.documentacao.yml` | Ler o OpenAPI em desenvolvimento; não vai no binário |
| `lizard` (+ `pathspec`, `pygments`) | `1.26.1` por hash em `scripts/ci/requisitos-metricas.txt` | Métricas informativas na CI completa |
| Padrão visual | Puck v1.11.0, em `design/` | Painel |

## Código reaproveitado

| Origem | Aqui | Prova |
| --- | --- | --- |
| Puck, `gateway-config.py` | `internal/perfil` | 21 casos exportados |
| Puck IA, `router/fallback.py` | `internal/rota` | 120 casos |
| Puck IA, `telemetry.py` | `internal/mascara` | 27 casos |
| Puck IA, `pricing.py` | `internal/custo` | 864 casos |

Quem dá a resposta certa é o Python original: `testes/exportar/exportar-casos.py <puck> <puck-ia>` regenera os JSON, que guardam o SHA-256 do arquivo de origem. De `session_auth.py`, `storage.py` e `langfuse_export.py` veio só a ideia; os testes são próprios.
