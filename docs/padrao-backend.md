# Contrato de back-end

Obrigatório em todo projeto com back-end. Este é o único texto normativo do Puck sobre o assunto: skills, papéis e guias explicam como aplicar, não reduzem a regra. O arquivo vai dentro do repositório porque sessões na nuvem não têm `~/.agents`.

**Desvio:** só com ADR aceito pelo dono **antes** do código. O ADR cita o ID da regra, e a exceção entra em `docs/arquitetura/padroes.json` com o motivo. Sem isso, o desvio é defeito e bloqueia o PR.

**Verificação:** `CI` = `scripts/ci/verificar-padroes.py` reprova. `Revisão` = item obrigatório do parecer do Yoda, do Neo ou do McQueen.

## Estrutura

| ID | Regra | Verificação |
|---|---|---|
| BE-01 | Fluxo `REST ou rotina → Actor → {Service, Builder, DAO, integração}`. Pasta por entidade, subpasta por função: `rest`, `rotina`, `actor`, `service`, `builder`, `dao`, `integracao`, `helper`, `dto`, `dominio`. Sem classe solta fora delas; `comum` e `configuracao` só para o que é de fato compartilhado | CI em Java; import em `restricoes.json` |
| BE-02 | O nome diz o papel: `CriarPedidoActor`, `PedidoService`, `PedidoDAO`, `PedidoBuilder`, `TextoHelper`, `PedidoRespostaDTO`. Um sufixo só para a borda HTTP em cada projeto. Sem abreviação | CI em Java |
| BE-03 | Interface começa com `I`. Todo DAO e toda integração externa têm interface (`IPedidoDAO`), e quem usa depende dela. Isto prevalece sobre o alerta contra interface de implementação única. Em Go e Python vale o contrato, com o nome idiomático da linguagem | CI em Java |
| BE-04 | Factory escolhe entre duas ou mais implementações irmãs. Com uma só, não criar | Revisão |

Responsabilidades: REST só traduz HTTP e DTO. Actor orquestra um caso de uso e é dono da transação. Service e domínio têm a regra, sem HTTP nem banco. DAO é o único que fala SQL. Integração é a única que fala com sistema externo.

## API

| ID | Regra | Verificação |
|---|---|---|
| BE-05 | Request e response sempre por DTO, com lista fechada de campos. Domínio e entidade não aparecem na borda; enum do domínio pode | CI em Java |
| BE-06 | Toda rota pública fica em `/api/v1/...`. Mudança aditiva mantém a versão; quebra cria a seguinte. Exceções: saúde, métricas, páginas e contrato definido por terceiro | CI em Java e Go |
| BE-07 | OpenAPI versionado em JSON no repositório, igual ao código, com teste que falha na divergência. Swagger UI disponível em desenvolvimento; em produção, desligado ou protegido | CI confere rotas em Java e Go; o teste do projeto confere os esquemas |
| BE-08 | Toda listagem é paginada no banco, com limite máximo. Tabela que cresce sem limite usa cursor. Autorização entra no `WHERE`, não em filtro na memória | CI em Java; Revisão |

## Dados

| ID | Regra | Verificação |
|---|---|---|
| BE-09 | Toda FK tem índice ou motivo registrado. Consulta de tabela que cresce não faz varredura completa: anexar `EXPLAIN` ao PR | CI para FK; Revisão |
| BE-10 | Cache tem dono, chave, prazo e gatilho de invalidação escritos junto do código. A escrita apaga a chave depois do commit. Saldo, estoque e outro dado disputado não são cacheados como fonte de decisão | Revisão |
| BE-11 | Ação que muda estado relevante grava registro só de inclusão: quem, o quê, quando, resultado e id de correlação. Log estruturado, com retenção definida, sem segredo nem dado pessoal | Revisão |

## Sistemas distribuídos

| ID | Regra | Verificação |
|---|---|---|
| BE-12 | Evento sai por **outbox**, na mesma transação do dado. Consumidor registra o evento numa **inbox**, na mesma transação do efeito. Escrita dupla é proibida | Revisão |
| BE-13 | Transação que passa por mais de um serviço é uma **saga**, com estados, compensação, prazo e conciliação escritos | Revisão |
| BE-14 | O HLD declara, por fluxo, o comportamento sob partição (CP ou AP), e a escolha do banco cita essa decisão em ADR | Revisão |

Aplicar BE-12 a BE-14 só quando houver mais de um serviço ou um efeito externo. Num monólito sem isso, escrever "não se aplica" e o motivo.

## Código

| ID | Regra | Verificação |
|---|---|---|
| BE-15 | **SOLID:** uma razão para mudar por classe; extensão por implementação nova, não por `if` de tipo; implementação troca sem surpreender quem usa; interface pequena; dependência aponta para a abstração | Revisão |
| BE-16 | **Object Calisthenics:** um nível de indentação, sem `else` evitável, primitivo com regra vira tipo, coleção com regra vira classe, um ponto por linha, nome inteiro, unidade pequena, poucos campos, comportamento no lugar de getter. DTO é isento dos dois últimos. Método acima de 20 linhas ou classe acima de 200 pede justificativa no parecer; não é limite automático | Revisão |

## Por linguagem

- **Java:** todas as regras, com os sufixos e o prefixo `I`.
- **Go:** as mesmas camadas, em arquivos ou subpacotes por entidade; interface pequena, no pacote que a consome, sem prefixo `I`.
- **Python:** as mesmas camadas; entrada e saída em modelo Pydantic com sufixo `DTO`; contrato por `Protocol`; módulo por papel.
