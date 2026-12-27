# 0010. PostgreSQL, partição e webhook sem outbox

Data: 27/12/2026 · Situação: proposta, aguarda o aceite do dono · Regras: BE-12 e BE-14 de [padrao-backend.md](../padrao-backend.md)

**Banco:** PostgreSQL, porque a posse do job e a cota pedem transação. Sem falar com ele, cada fluxo se comporta assim:

| Fluxo | Escolha | O que acontece sem o banco |
|---|---|---|
| Conferir chave | CP | Vale a memória de 5 segundos; depois, `503` |
| Reservar a cota do mês | CP na primeira leitura do mês, AP depois | Sem o valor inicial, `503`; com ele, segue pela memória, e a soma não gravada se perde ao reiniciar |
| Medidas de uso | AP | O pedido segue; a perda aparece em `iris_medidas_perdidas_total` |
| Jobs | CP | Não cria, não assume e não conclui |

**Webhook sem outbox:** o contrato pede que o evento seja gravado na mesma transação do dado. Aqui isso guardaria a resposta no banco, o que o invariante 1 e o [ADR 0004](0004-resultado-fora-do-banco.md) proíbem. No lugar:

- a linha do job, com `webhook = 'pendente'`, faz o papel do registro de saída;
- o job só é concluído depois da tentativa de entrega; se a Íris cair antes, a posse vence e ele roda de novo;
- quem recebe precisa ignorar `id` repetido, que é a inbox do outro lado.

**Custo:** depois de uma queda, o modelo é chamado de novo e o texto pode ser diferente. Esgotadas as tentativas de entrega, o job fica com `webhook = 'falhou'` e não há reenvio automático.

**Rever quando** um cliente não puder receber entrega repetida, ou houver mais de uma instância.
