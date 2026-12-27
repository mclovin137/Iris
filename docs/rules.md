# Regras do projeto Íris

Contrato do projeto, apontado por `AGENTS.md`/`CLAUDE.md`. A política global está em `~/.agents/rules.md` (níveis leve, normal e crítica; revisão e QA proporcionais ao risco). As regras abaixo só acrescentam ou restringem.

## Ordem de prioridades

Segurança > desempenho > qualidade de código > tempo de desenvolvimento. Em conflito, a prioridade maior vence e a escolha fica registrada na PR.

## Invariantes

1. **O texto de pedidos e respostas nunca vai para log, banco, métrica, trace nem MCP.** A exceção é `job.entrada`, apagada na gravação que encerra o job. Erro de provedor também não: ele costuma repetir o pedido.
2. **Perfil `proibida` nunca chega a provedor externo**, nem na reserva, no canário ou no cache por semelhança.
3. Depois do primeiro byte não há troca de modelo.
4. Todo pedido tem um prazo só, que inclui fila e tentativas.
5. O cliente que sai cancela a geração em menos de 100 ms.
6. Valor ausente (tokens, custo, aprovação) fica sem número, nunca zero.
7. Só grava no job quem tem o número de posse atual.
8. O endereço do webhook vem do cadastro, nunca do pedido.

Mudança que toque um invariante traz o teste que o prova.

## Regras específicas

- **Back-end:** [padrao-backend.md](padrao-backend.md) (BE-01 a BE-16) é obrigatório. `scripts/ci/verificar-padroes.py` confere rota, OpenAPI e índice; camadas e SQL ficam com `scripts/ci/architecture-review.sh` e a revisão.
- **Superfícies críticas:** `acesso`, `mascara`, `rota`, `proxy` (corpo e reserva), `job` (posse e webhook), migrações, `config/`, CI. Exigem a rodada curta do Neo antes do merge.
- **Branch e merge:** task vai para `dev` por PR; `dev → main` só em promoção de versão, com CI completa, revisão e autorização do dono.
- **Idioma:** código, testes e documentos em português. Nome de pacote no singular.
- **Dependência nova** só fora do caminho do pedido, e registrada em `docs/lib.md`.
- **Nome de modelo** só em `config/`.
- Segredos nunca entram no repositório; a configuração cita só o nome da variável.

## Arquivos padrão

Inventário de bibliotecas em `docs/lib.md` e comandos de verificação em `docs/verificacao.md`. Nenhum resultado de teste, custo ou economia é presumido por existir documentação.
