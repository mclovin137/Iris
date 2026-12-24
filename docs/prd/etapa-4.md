# PRD da etapa 4: Ponte com o Puck

**Versão:** v0.4.0 · **Nível:** crítica

**Entrega.** MCP de leitura, perfis de desenvolvimento e saída do LiteLLM.

**Aceite.** Claude Code e Codex usam as cinco ferramentas; os testes do gateway antigo passam na Íris.

**Fora desta etapa:** qualquer ferramenta de escrita e o formato `/v1/messages`.

## Tasks e casos de teste

| # | Task | Prova | Situação |
|---|---|---|---|
| 1 | Cinco ferramentas, só com chave de leitura | `TestMCP` | feito |
| 2 | Conectar o Claude Code | `claude mcp list` | feito: conectou, e a chave de produto foi recusada |
| 3 | Conectar o Codex | Uso das cinco ferramentas | **falta: exige a sua conta** |
| 4 | Perfis `puck/local` e `puck/leve` | `TestArquivosDoRepositorio` | feito |
| 5 | Política do gateway antigo aceita e recusada igual | `TestPoliticaDoPuck` | feito |
| 6 | Tirar o LiteLLM do Puck | PR no Puck | **falta: a sua decisão sobre o uso atual** |
