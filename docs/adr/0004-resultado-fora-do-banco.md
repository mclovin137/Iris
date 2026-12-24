# 0004. O resultado do job não vai para o banco

Data: 24/12/2026 · Situação: proposta, vale até a revisão do dono

A regra é nunca guardar resposta. O resultado sai pelo webhook e fica uma hora em memória. Se a Íris cair entre gerar e entregar, a posse vence e o job roda de novo. Por isso a entrega é ao menos uma vez, e quem recebe ignora ID repetido.

**Rever quando** algum cliente não puder receber webhook e precisar do resultado depois de uma hora.
