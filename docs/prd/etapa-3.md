# PRD da etapa 3: Horatio (fecha o MVP)

**Versão:** v0.3.0 · **Nível:** normal

**Entrega.** Integração, feedback e métricas.

**Aceite.** O Horatio não tem mais chave de provedor e responde pela Íris na URL pública.

**Fora desta etapa:** troca automática de modelo por avaliação.

## Tasks e casos de teste

| # | Task | Prova | Situação |
|---|---|---|---|
| 1 | Registrar as medidas em lote | `TestFecharGravaOQueFalta` | feito |
| 2 | Avaliação ligada ao modelo e à versão | `TestAvaliacao` | feito |
| 3 | Custo pela tabela datada | `TestCustosDoPuckIA` | feito |
| 4 | Métricas do Prometheus | `TestTextoNuncaApareceNoLogNemNoRegistro` | feito |
| 5 | Provedor `iris` no Horatio | PR no repositório do Horatio | feito: [PR 16](https://github.com/mclovin137/Horatio/pull/16), testado com provedor falso |
| 6 | Horatio publicado respondendo pela Íris | Conversa na URL pública | **falta: publicação dos dois** |
