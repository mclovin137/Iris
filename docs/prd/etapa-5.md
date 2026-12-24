# PRD da etapa 5: Filas e jobs

**Versão:** v0.5.0 · **Nível:** crítica

**Entrega.** Limite por perfil, jobs, JSON Schema e webhook.

**Aceite.** Um lote de 100 relatórios não atrasa o suporte além da meta.

**Fora desta etapa:** agendamento e prioridade entre jobs do mesmo perfil.

## Tasks e casos de teste

| # | Task | Prova | Situação |
|---|---|---|---|
| 1 | Fila com prioridade por provedor e perfil | `TestFilaRespeitaPrioridade` | feito |
| 2 | Posse numerada: atrasado não grava | `TestAtrasadoNaoGrava` | feito |
| 3 | Morte na última tentativa encerra o job | `TestMorteNaUltimaTentativaEncerra` | feito |
| 4 | Resultado validado por JSON Schema | `TestJobComEsquemaEWebhookAssinado` | feito |
| 5 | Webhook assinado, para host cadastrado e IP público | `TestWebhookRecusaRedeInterna` | feito |
| 6 | Texto apagado no fim, garantido pelo banco | `TestAtrasadoNaoGrava` | feito |
| 7 | Idempotência | TestIdempotencia, TestJobsPelaAPI | feito |
| 8 | Lote de 100 com suporte junto | `TestLoteNaoAtrasaSuporte` | feito |
| 9 | Revisão de segurança independente (Neo) | Duas rodadas em 24/12/2026 | corrigido no PR 9; **falta conferir as últimas correções** |
