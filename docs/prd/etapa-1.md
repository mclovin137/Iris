# PRD da etapa 1: Perfis e troca

**Versão:** v0.1.0 · **Nível:** normal

**Entrega.** Configuração em YAML, rota com justificativa, prazo único e reserva.

**Aceite.** Modelo lento, vazio ou fora do ar troca dentro do prazo, em teste.

**Fora desta etapa:** chaves e disjuntor.

## Tasks e casos de teste

| # | Task | Prova | Situação |
|---|---|---|---|
| 1 | Validar o YAML e recusar o que o gateway do Puck recusa | TestPoliticaDoPuck, TestRecusas | feito |
| 2 | Trocar sem reiniciar; inválido mantém o anterior | `TestTrocaSemReiniciar` | feito |
| 3 | Rota pura, com motivo por modelo | `TestDecidir` | feito |
| 4 | Limite de tentativas igual ao do Puck IA | `TestTentativasDoPuckIA` | feito |
| 5 | Um prazo por pedido | `TestPrazoTotalEUmSo` | feito |
| 6 | Sem troca depois do primeiro byte | `TestQuedaDepoisDoPrimeiroByteNaoTroca` | feito |
| 7 | Reservas: mensagem, palavra-chave, erro e job | `TestReservas` | feito |
