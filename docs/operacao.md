# Operação

## Publicar na VM

1. `cp .env.example .env` e preencha. Provedor sem chave só sai da rota; não impede a subida.
2. `docker compose up -d --build`. A Íris fica em `127.0.0.1:8088`.
3. Publique com HTTPS pelo mesmo túnel ou proxy que já serve o Ariel e a Miranda. O proxy não pode juntar a resposta antes de repassar, senão o streaming chega de uma vez.
4. `curl https://<endereço>/pronto`.
5. Confira os modelos no log: `o provedor não oferece mais este modelo` pede troca em `config/iris.yaml`.

A versão pública usa **só dados sintéticos**. O nível gratuito do Gemini permite que o Google use os pedidos para melhorar os produtos dele.

**Plano B:** o binário cabe no Render, com o banco no Neon (`IRIS_BANCO_URL`).

## Chaves

```bash
docker compose exec iris /iris chave criar -cliente horatio -perfis suporte,decisao
docker compose exec iris /iris chave criar -cliente ariel -perfis relatorio -webhook https://ariel.exemplo/iris
docker compose exec iris /iris chave criar -cliente puck -tipo leitura -dias 90
docker compose exec iris /iris chave criar -cliente painel -tipo operacao
docker compose exec iris /iris chave revogar -cliente horatio
```

A chave aparece uma vez. Para trocar sem parar: crie a nova, atualize o sistema e rode `iris chave revogar -cliente horatio -antigas`, que mantém a mais nova. Sem `-antigas`, todas as chaves do cliente caem. O host do webhook precisa estar em `hosts_webhook`.

## Mudar um perfil

É um PR em `config/iris.yaml`. Confira antes com `iris validar config/iris.yaml`. A Íris relê o arquivo a cada 2 s; se ele for inválido, o anterior continua valendo e o painel avisa.

## No computador, com o Ollama

Assume o papel do gateway LiteLLM do Puck, com os mesmos nomes `puck/local` e `puck/leve`.

```bash
OLLAMA_CONTEXT_LENGTH=8192 ollama serve      # o /v1 do Ollama não recebe o tamanho da janela
export IRIS_CONFIG=config/local.yaml IRIS_CLIENTES=clientes.local.yaml
printf 'clientes: []\n' > clientes.local.yaml
iris chave criar -cliente dev -perfis puck/local   # mostra o bloco para colar no arquivo
iris servir
```

`somente_local: true` recusa qualquer provedor fora da máquina. Sem banco não há jobs, e as medidas somem ao reiniciar.

## MCP para os agentes do Puck

```bash
claude mcp add --transport http iris https://<endereço>/mcp --header "Authorization: Bearer $IRIS_CHAVE_LEITURA"
```

No Codex, em `~/.codex/config.toml`:

```toml
[mcp_servers.iris]
url = "https://<endereço>/mcp"
bearer_token_env_var = "IRIS_CHAVE_LEITURA"
```

Ferramentas: `iris_perfis`, `iris_validar_perfil`, `iris_simular_rota`, `iris_saude` e `iris_uso`. Todas de leitura.

## Painel

Já vem no binário, em `/painel/`. Para hospedar na Cloudflare:

```bash
implantacao/painel/montar.sh https://<endereço-da-iris>
npx wrangler deploy -c implantacao/painel/wrangler.jsonc
```

Depois, ponha o endereço do painel em `IRIS_ORIGEM_PAINEL` e reinicie.

Ao atualizar, publique primeiro o servidor e só depois o painel: ele chama `/api/v1`, e um servidor antigo responde 404.

## Quando algo dá errado

| Sinal | Causa provável |
|---|---|
| Muita resposta degradada | Veja "Modelos agora" no painel: sem chave, cota esgotada ou fora da rota por falhas |
| `tempo` em `iris_tentativas_falhas_total` | O prazo do primeiro texto está curto para os modelos reais; ajuste o perfil |
| `iris_medidas_perdidas_total` subindo | O banco não acompanha; os pedidos continuam sendo atendidos |
| Job com `posse_vencida` | A Íris caiu na última tentativa |

Ao parar, a Íris termina os pedidos em até 25 s e devolve os jobs à fila sem gastar tentativa.
