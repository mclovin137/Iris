# PRD da etapa 8: Extensões

**Versão:** v0.8.0 · **Nível:** normal

**Entrega.** Canário por conversa, cache por semelhança restrito e segunda tentativa em paralelo.

**Aceite.** Cada uma desligada por padrão e com teste próprio.

**Fora desta etapa:** ligar as extensões sem medida: em `config/iris.yaml`, só a segunda tentativa está ligada.

## Tasks e casos de teste

| # | Task | Prova | Situação |
|---|---|---|---|
| 1 | Canário: a conversa não muda de modelo | `TestCanarioPorConversa` | feito |
| 2 | Cache por semelhança só para perguntas gerais | `TestCacheSoComMarcaDeGeral` | feito |
| 3 | Segunda tentativa em paralelo | `TestSegundaTentativaEmParalelo` | feito |
| 4 | Ajustar limiares com tráfego real | Medidas de uma semana | **falta: uso real** |
