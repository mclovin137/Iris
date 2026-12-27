# API

As rotas próprias ficam em `/api/v1` e estão em [api/openapi.json](api/openapi.json). `/v1/chat/completions` e `/v1/models` são o contrato da OpenAI e não mudam de endereço.

**Transição:** `/v1/jobs`, `/v1/feedback` e `/v1/operacao/...` ainda respondem igual, com os cabeçalhos `Deprecation` e `Link` para o endereço novo. Cada uso sai no log como `rota antiga em uso`, com o cliente. Quando parar, os apelidos saem.

Autenticação: `Authorization: Bearer iris_…`. Há três tipos de chave, e cada uma só abre a sua porta: `produto`, `leitura` (MCP) e `operacao` (painel e métricas).

## `POST /v1/chat/completions`

Formato da OpenAI. No campo `model` vai o **perfil** ou um apelido dele. Seguem para o modelo: `messages`, `temperature`, `top_p`, `stop`, `seed`, `tools`, `tool_choice`, `parallel_tool_calls`, `response_format`, `presence_penalty`, `frequency_penalty`, `logit_bias`, `reasoning_effort` e o limite de saída. Os outros campos, como `user` e `metadata`, ficam na Íris e são descartados, assim como campos desconhecidos dentro de cada mensagem.

| Cabeçalho do pedido | Efeito |
|---|---|
| `X-Iris-Conversa` | Identificador da conversa, para o canário não trocar de modelo no meio. Use um valor sem dado pessoal |
| `X-Iris-Cache: geral` | Afirma que a resposta **não depende da pessoa**. Só com ela o cache age, e só em pergunta única |
| `Idempotency-Key` | Usado se o pedido virar job |

| Cabeçalho da resposta | Significado |
|---|---|
| `X-Iris-Id` | Guarde para avaliar a resposta |
| `X-Iris-Modelo` | Modelo que respondeu; ausente na reserva |
| `X-Iris-Degradado: true` | Nenhum modelo respondeu, e o texto é a reserva do perfil |
| `X-Iris-Versao` | Versão da configuração usada |

No streaming, resposta completa termina com `data: [DONE]`. Se o modelo cair no meio, chega um evento com `error.code = resposta_interrompida` e **não** há `[DONE]`.

Perfil com reserva `job` responde `202` com o ID do job, mesmo que o pedido seja de streaming.

**Perfil mascarado e ferramentas:** o modelo externo recebe `[cpf]`, `[cnpj]`, `[telefone]`… no lugar do valor, e a troca não é desfeita na volta. Se ele chamar uma ferramenta com esse dado, o argumento chega como `[cnpj]`. Sistema que consulta por documento deve tirar o valor da mensagem original ou usar um perfil local.

## `POST /api/v1/jobs` e `GET /api/v1/jobs/{id}`

```json
{"pedido": {"model": "relatorio", "messages": [{"role": "user", "content": "…"}]},
 "esquema": {"type": "object", "required": ["resumo"]},
 "max_tentativas": 5}
```

`esquema` (JSON Schema) é opcional: resposta fora do formato conta como falha e passa para o próximo modelo. Ele pode usar `$ref` só para `#/$defs/…` ou `#/definitions/…`, sem ciclo, e tem limite de 32 KiB e 2.000 nós com as referências expandidas.

`Idempotency-Key` repetida devolve o mesmo job; com outro pedido, `409`. Depois que o job termina, a Íris já apagou o texto e não tem o que comparar: a chave repetida devolve o job antigo, mesmo com pedido diferente. Use uma chave por operação.

O resultado sai pelo webhook e fica **uma hora em memória** para o `GET`. Depois disso, ou se a Íris reiniciar, `resultado_expirado` vem `true`. O endereço do webhook é o do cadastro do cliente, nunca o do pedido.

### Webhook

`X-Iris-Assinatura: t=<segundos>,v1=<hex>`, em que `v1 = HMAC-SHA256(segredo, "<t>." + corpo)`. Quem recebe deve comparar em tempo constante, recusar `t` com mais de 5 minutos e **ignorar `id` repetido**: a entrega é ao menos uma vez.

## `POST /api/v1/feedback`

`{"id": "<X-Iris-Id>", "util": true}` → `204`. Mandar de novo troca a avaliação. Só o próprio cliente avalia, e reserva não é avaliável. Não há campo de texto, de propósito.

## Outros

`GET /v1/models` lista os perfis da chave. `GET /saude` e `GET /pronto` não pedem chave. `GET /metricas` (Prometheus) e `GET /api/v1/operacao/{uso,saude,perfis}` pedem chave de operação. `/mcp` pede chave de leitura.

## Erros

`{"error": {"code": "…", "message": "…", "type": "…"}}`

| Status | `code` | O que fazer |
|---|---|---|
| 400 | `pedido_recusado` | Os modelos recusaram este pedido; confira ferramentas e formato |
| 400 | `somente_job` | Use `/api/v1/jobs` |
| 401 | `chave_ausente`, `chave_invalida` | Confira a chave |
| 403 | `perfil_nao_permitido`, `tipo_de_chave` | A chave não tem esse perfil ou não é desse tipo |
| 413 | `corpo_grande` | Limite de 4 MiB; 1 MiB para job |
| 429 | `limite_de_pedidos`, `limite_de_tokens` | Espere o `Retry-After` ou o próximo mês |
| 429 | `jobs_demais` | 200 jobs ou 20 MiB esperando por cliente; espere terminarem |
| 503 | `ocupado` | Muitos pedidos grandes ao mesmo tempo; tente em 1 s |
| 503 | `sem_modelo` | Use a reserva do seu sistema |

**Todo cliente precisa da própria reserva**, porque a Íris também pode estar fora do ar.
