# 0009. Camadas por arquivo, com o conceito como pacote no caminho do pedido

Data: 27/12/2026 · Situação: proposta, aguarda o aceite do dono · Regra: BE-01 de [padrao-backend.md](../padrao-backend.md)

**Decisão:** as camadas do contrato valem na Íris, separadas por arquivo e não por subpacote. O pacote continua sendo o assunto.

| Camada | Onde fica |
|---|---|
| Borda HTTP e DTO | `api`, um arquivo por entidade, e `dto.go`; `consulta/dto.go` serve ao painel e ao MCP |
| Rotina | `job/trabalhador.go`, `cmd/iris` |
| Caso de uso | `*_actor.go` em `job`, `acesso` e `registro`; `proxy.Servico` no pedido de conversa; `consulta` nas leituras |
| Regra | `dominio.go` e `esquema.go` em `job`; os pacotes `rota`, `perfil`, `mascara`, `custo` e `resiliencia` |
| DAO | `banco/*_dao.go`, o único que importa o driver; a interface fica no pacote que a usa |
| Integração | `provedor`, `job/webhook.go`, `telemetria/otlp.go` |

**Por que não uma pasta por entidade em `rota`, `provedor`, `resiliencia` e `mascara`:**

- Eles não são entidades. São regras que todo pedido atravessa, e conversa e job usam as mesmas. Dentro de uma entidade, a outra teria de importá-la.
- `rota` é função pura e `mascara` não conhece HTTP. A CI prova isso hoje pelas importações; em subpastas de uma entidade, a prova ficaria mais fraca.
- Em Go, subpacote por camada obriga a exportar o que hoje é privado, como o texto do job em memória.
- Mover o caminho do pedido não traz ganho e arrisca os invariantes 3, 4 e 5.

**Custo:** quem vem dos projetos em Java não acha `rest/`, `actor/` e `dao/`. A tabela acima e o sufixo do arquivo resolvem.

**Como se garante:** `scripts/ci/architecture-review.sh` recusa importação fora da tabela, driver de banco fora de `banco` e `net/http` fora da borda e das integrações.

**Rever quando** um pacote passar de uma entidade ou de cerca de dez arquivos.
