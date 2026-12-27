# Comandos de verificação

Este arquivo guarda comandos e alcance, não resultados. Evidências pertencem à PR, com SHA e limitações. Precisa de Go 1.26 e de Docker, ou de um PostgreSQL em `IRIS_TESTE_BANCO`.

| Comando, na raiz | O que comprova | Limite |
| --- | --- | --- |
| `scripts/ci/test-review.sh` | Todos os testes, com detector de corrida e PostgreSQL real | Provedor falso; não chama modelo de verdade |
| `scripts/ci/lint.sh` | `gofmt` e `go vet` | |
| `scripts/ci/architecture-review.sh` | Fronteiras entre pacotes, SQL só em `banco`, rede só na borda e nas integrações | Só importações |
| `python3 -I scripts/ci/verificar-padroes.py` | Rota em `/api/v1`, rota no OpenAPI e índice em FK | Em Go não confere camadas, nomes nem DTO |
| `go test ./internal/api -run TestOpenAPI -atualizar` | Regrava `docs/api/openapi.json` a partir dos DTOs; sem `-atualizar`, falha se diferir | |
| `docker compose -f compose.documentacao.yml up` | Swagger UI em `http://127.0.0.1:8089`, só em desenvolvimento | Só leitura; a Íris não serve essa página |
| `scripts/ci/security-review.sh` | `govulncheck` | Precisa de rede |
| `testes/sobrecarga.sh` | Sobrecarga até o primeiro texto, com os binários reais; falha acima de 5 ms no p99 | Mede a máquina em que roda; fora da CI, porque o runner oscila |
| `go run ./cmd/iris validar config/iris.yaml` | Configuração válida | Não confere se o modelo existe |
| `python3 design/verificar-visual.py` | Cores do painel só por token e contraste AA | |
| `go test ./internal/mascara -fuzz FuzzJSON -fuzztime 1m` | Máscara com entrada ao acaso | |
| `gitleaks dir --redact .` | Segredos no diretório | Não substitui a guarda de commits |

A CI rápida (`ci-rapida.yml`, PR para `dev`) roda sintaxe, lint, testes e segredos. A completa (`ci.yml`, PR para `main`) separa code, security, test e architecture review; o job obrigatório é o `gate`.
