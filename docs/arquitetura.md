# Arquitetura

Um binário em Go e um PostgreSQL. Uma instância ([ADR 0003](adr/0003-estado-em-memoria.md)).

## Um pedido

1. `acesso` confere a chave, o escopo e reserva a cota.
2. O pedido lê a versão da configuração em vigor e a mantém até o fim.
3. `rota` filtra a cadeia e registra por que cada modelo saiu.
4. `proxy` chama o primeiro. Sem conteúdo na parte dele do prazo, cancela e tenta o próximo. Com `segunda_tentativa`, o próximo começa em paralelo e ganha quem falar primeiro.
5. Depois do primeiro byte não há troca: falha encerra com erro claro.
6. Sem modelo, vale a reserva do perfil.
7. O registro (modelo, tempos, tokens e resultado, sem texto) é gravado em lote, fora do caminho do pedido.

## Pacotes

`scripts/ci/architecture-review.sh` faz a CI falhar se um pacote importar o que não deve. As camadas do contrato de back-end ficam em arquivos (`*_actor.go`, `*_dao.go`, `dto.go`), pelo motivo do [ADR 0009](adr/0009-camadas-por-arquivo.md).

| Pacote | Faz | Não faz |
|---|---|---|
| `perfil` | Lê, valida e troca a configuração | Chamadas de rede |
| `rota` | Decide a cadeia; função pura | Medir tempo, acessar rede |
| `proxy` | Tentativas, prazos, troca, streaming, reserva | Escolher modelo |
| `provedor` | Fala com os modelos e classifica o erro; `provedor/falso` simula defeitos | Decidir nova tentativa |
| `resiliencia` | Disjuntor por modelo e filas por prioridade | Conhecer HTTP |
| `acesso` | Chave, escopo e cota | Conhecer modelos |
| `mascara` | Tira dados pessoais e segredos | Reconhecer nomes e endereços |
| `job` | Casos de uso do job, rotina, posse, webhook | Guardar o texto após o fim |
| `banco` | Um DAO por entidade, em PostgreSQL ou memória; só ele fala SQL | Decidir regra; guardar texto |
| `cache` | Respostas gerais, em memória | Agir sem a marca de quem chama |
| `consulta`, `ponte`, `api` | Leituras, MCP e HTTP, sempre por DTO | Falar com o banco |
| `custo`, `registro`, `telemetria` | Preço, medidas, Prometheus e OTLP | Levar texto |

## Quatro barreiras para dado que não pode sair

1. **Configuração:** perfil `proibida` com provedor externo é recusado na carga.
2. **Rota:** tira o externo mesmo que a configuração chegue errada.
3. **Corpo:** `proxy` confere de novo antes de montar o pedido.
4. **Conexão:** provedor marcado como local só conecta em endereço privado, mesmo que o DNS mude.

O mascaramento é complemento. Ele não reconhece nomes: um perfil com nomes de pessoas deve proibir a saída.

## Dados

| Tabela | Conteúdo | Guarda |
|---|---|---|
| `cliente` | Hash da chave, perfis e webhook | Até apagar |
| `chamada` | Medidas de cada pedido | 365 dias |
| `feedback` | Útil ou não útil | 90 dias |
| `job` | Situação e posse; a entrada só enquanto ativo, garantido por `CHECK` | 30 dias |
| `cota` | Tokens por cliente, perfil e mês | Até apagar |
