# PRD da etapa 0: Repassar

**Versão:** v0.0.0 · **Nível:** normal

**Entrega.** Proxy no formato da OpenAI, com e sem streaming, e provedor falso com defeitos.

**Aceite.** Menos de 5 ms no p99; desconectar cancela em 100 ms.

**Fora desta etapa:** troca de modelo e chaves.

## Tasks e casos de teste

| # | Task | Prova | Situação |
|---|---|---|---|
| 1 | Template do Puck com stack Go | `scripts/ci` | feito |
| 2 | Exportar os casos do Puck e do Puck IA para JSON | `testes/exportar` | feito |
| 3 | Provedor falso: lento, vazio, travado, 429, 500, 400 e queda no meio | `TestTrocaDeModelo` | feito |
| 4 | Repassar com e sem streaming | `TestRespostaInteiraEStreaming` | feito |
| 5 | Cancelar quando o cliente sai | `TestDesconectarCancela` | feito |
| 6 | Medir a sobrecarga | `testes/sobrecarga.sh` | feito |
| 7 | Publicar na VM com Workers AI | `/pronto` no endereço público | **falta: VM e chaves** |
