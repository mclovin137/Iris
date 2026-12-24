# Roadmap da Íris

Cada etapa é uma versão, com PRD, até 10 tasks e a prova de cada uma. O código das etapas 0 a 8 entrou na `dev` em 24/12/2026, com a CI rápida verde. Nos PRDs, "feito" é task concluída. Medidas de 24/12/2026, com provedor falso, numa máquina de 2 núcleos.

## O que falta para fechar

| O quê | Etapa | De quem depende |
|---|---|---|
| Conferência independente das correções da 2ª rodada do Neo, antes de promover para a `main` | 2, 5 e 6 | Dono |
| Fixar as imagens Docker por digest | 0 | Máquina com Docker |
| VM, chaves da Cloudflare, do Gemini e da Groq, e endereço com HTTPS | 0 | Dono |
| Ajustar os prazos com o tempo real do primeiro texto | 0 e 1 | Publicação |
| Horatio publicado usando a Íris | 3 (fecha o MVP) | Publicação dos dois |
| Testar os perfis locais com o Ollama de verdade | 4 | Computador do dono |
| Conectar o Codex pelo MCP | 4 | Conta do dono |
| Dizer se o gateway LiteLLM ainda é usado, para tirá-lo do Puck | 4 | Dono |
| Painel na Cloudflare e Langfuse | 6 | Contas do dono |
| Miranda e Ariel | 7 | A Íris no ar |

## Etapas

### v0.0.0 — Etapa 0: Repassar · status: na `dev`, com pendência externa

**Pronto quando:** Menos de 5 ms no p99; desconectar cancela em 100 ms. [PRD](prd/etapa-0.md)

### v0.1.0 — Etapa 1: Perfis e troca · status: na `dev`

**Pronto quando:** Modelo lento, vazio ou fora do ar troca dentro do prazo, em teste. [PRD](prd/etapa-1.md)

### v0.2.0 — Etapa 2: Proteção · status: na `dev`, com pendência externa

**Pronto quando:** Nenhum perfil proibido chega a um provedor externo, nem na reserva. [PRD](prd/etapa-2.md)

### v0.3.0 — Etapa 3: Horatio (fecha o MVP) · status: na `dev`, com pendência externa

**Pronto quando:** O Horatio não tem mais chave de provedor e responde pela Íris na URL pública. [PRD](prd/etapa-3.md)

### v0.4.0 — Etapa 4: Ponte com o Puck · status: na `dev`, com pendência externa

**Pronto quando:** Claude Code e Codex usam as cinco ferramentas; os testes do gateway antigo passam na Íris. [PRD](prd/etapa-4.md)

### v0.5.0 — Etapa 5: Filas e jobs · status: na `dev`, com pendência externa

**Pronto quando:** Um lote de 100 relatórios não atrasa o suporte além da meta. [PRD](prd/etapa-5.md)

### v0.6.0 — Etapa 6: Painel e cache exato · status: na `dev`, com pendência externa

**Pronto quando:** Dá para dizer qual modelo atende melhor cada perfil, com o tamanho da amostra. [PRD](prd/etapa-6.md)

### v0.7.0 — Etapa 7: Outros clientes · status: na `dev`, com pendência externa

**Pronto quando:** Cada um funciona com a Íris desligada, pela própria reserva. [PRD](prd/etapa-7.md)

### v0.8.0 — Etapa 8: Extensões · status: na `dev`, com pendência externa

**Pronto quando:** Cada uma desligada por padrão e com teste próprio. [PRD](prd/etapa-8.md)

## Medidas

| Meta | Medido | Como |
|---|---|---|
| Menos de 5 ms no p99 | 1,5 a 2,6 ms | `testes/sobrecarga.sh`, 5.000 pedidos por caminho, com e sem PostgreSQL |
| Desconectar cancela em 100 ms | Menos de 100 ms, antes e durante o texto | `TestDesconectarCancela` |
| 100 relatórios não atrasam o suporte | Pior espera de 4 ms | `TestLoteNaoAtrasaSuporte` |

São medidas da Íris, não dos modelos. O tempo até o primeiro texto com Workers AI, Gemini e Groq ainda não foi medido.

## Revisão de segurança

O Neo fez duas rodadas em 24/12/2026 e reprovou nas duas. Os achados da primeira e da segunda foram corrigidos no PR 9, cada um com teste (`parecer_test.go`, `saida_test.go` e `mascara_test.go`). As últimas correções **não passaram por uma terceira rodada**: a prova delas são os testes de regressão. Pendente do parecer: imagens Docker por digest.

Daqui em diante, mudança de banco é sempre uma migração nova; `001` e `002` não mudam mais.
