# PRD da etapa 2: Proteção

**Versão:** v0.2.0 · **Nível:** crítica

**Entrega.** Chaves, escopo, cotas, disjuntor e mascaramento.

**Aceite.** Nenhum perfil proibido chega a um provedor externo, nem na reserva.

**Fora desta etapa:** reconhecer nomes de pessoas; por isso o perfil decide se o dado sai.

## Tasks e casos de teste

| # | Task | Prova | Situação |
|---|---|---|---|
| 1 | Chave só como hash, com prazo e revogação | TestPorteiro, TestClientesECotas | feito |
| 2 | Escopo por perfil e por tipo de chave | `TestAcesso` | feito |
| 3 | Cota por minuto e por mês, com pedidos simultâneos | `TestCotaDeTokensComPedidosSimultaneos` | feito |
| 4 | Disjuntor com uma sonda e pausa no 429 | TestDisjuntor, TestDisjuntorEPausaDeCota | feito |
| 5 | Mascarar CPF, CNPJ, e-mail, telefone, cartão, CEP e chaves | TestTexto, TestSegredosDoPuckIA | feito |
| 6 | Proibido não sai: configuração, rota, corpo e conexão | TestProibidoNuncaTemExterno, TestCorpoPorTipoDeSaida, TestInternoNaoAlcancaEnderecoPublico | feito |
| 7 | Texto fora de log, banco, métrica e trace | `TestTextoNuncaApareceNoLogNemNoRegistro` | feito |
| 8 | Revisão de segurança independente (Neo) | Duas rodadas em 24/12/2026 | corrigido no PR 9; **falta conferir as últimas correções** |
