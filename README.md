# Íris

Gateway de IA para os meus sistemas. Cada pedido chega com um **perfil** (suporte, relatório…), e a Íris decide qual modelo chamar, quanto esperar e o que responder quando ele falha. Quem chama não sabe nem escolhe o modelo.

- API no formato da OpenAI, com e sem streaming.
- Troca de modelo antes do primeiro byte, com um prazo só para o pedido inteiro.
- Perfil que proíbe saída de dados nunca chega a um provedor externo; o "mascarado" tira CPF, CNPJ, e-mail, telefone, cartão e chaves.
- Jobs para pedidos demorados, com JSON Schema e webhook assinado.
- O texto de pedidos e respostas não vai para log nem banco. A exceção é a entrada do job, apagada ao terminar.
- MCP só de leitura para os agentes do Puck e painel de operação.

## Ver funcionando em um minuto, sem chave alguma

Precisa de Go 1.26 e de um PostgreSQL vazio.

```bash
export IRIS_CONFIG=config/demonstracao.yaml IRIS_BANCO_URL='postgres://usuario:senha@localhost/iris'
go build -o iris ./cmd/iris
./iris falso &                                             # provedor de mentira
CHAVE=$(./iris chave criar -cliente teste -perfis troca)
./iris servir &
curl -i -H "Authorization: Bearer $CHAVE" http://127.0.0.1:8088/v1/chat/completions \
  -d '{"model":"troca","messages":[{"role":"user","content":"oi"}]}'
```

O perfil `troca` passa por um modelo que responde vazio e por outro travado antes de achar o bom: veja `X-Iris-Modelo` na resposta.

## Documentos

| Documento | Para quê |
|---|---|
| [API](docs/api.md) | Integrar um sistema |
| [Operação](docs/operacao.md) | Publicar, criar chaves, usar no computador com Ollama, ligar o MCP |
| [Arquitetura](docs/arquitetura.md) | Pacotes, caminho de um pedido, dados |
| [Roadmap](docs/roadmap.md) | O que foi feito e o que falta |
| [Decisões](docs/adr/README.md) | Por que é assim |
