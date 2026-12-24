# PRD da etapa 6: Painel e cache exato

**Versão:** v0.6.0 · **Nível:** normal

**Entrega.** Aprovação, custo e estado dos modelos.

**Aceite.** Dá para dizer qual modelo atende melhor cada perfil, com o tamanho da amostra.

**Fora desta etapa:** texto de conversas no painel.

## Tasks e casos de teste

| # | Task | Prova | Situação |
|---|---|---|---|
| 1 | Comparar com margem de erro e amostra mínima | `TestComparar` | feito |
| 2 | Painel com o padrão visual do Puck | TestPainelECORS, `verificar-visual.py` | feito |
| 3 | Cache exato só com a marca de geral | `TestCacheSoComMarcaDeGeral` | feito |
| 4 | OTLP para o Langfuse, sem duplicar no reenvio | `TestReenvioUsaOsMesmosIDs` | feito com receptor de teste; **falta: Langfuse real** |
| 5 | Verificação diária dos nomes de modelo | `TestVerificacaoDosNomes` | feito |
| 6 | Painel na Cloudflare | Endereço `workers.dev` | **falta: a sua conta** |
