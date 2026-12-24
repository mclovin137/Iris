-- Nenhuma coluna guarda texto de pedido ou resposta. A exceção é job.entrada, apagada no fim.
CREATE TABLE cliente (
    chave_hash  text PRIMARY KEY CHECK (chave_hash ~ '^[0-9a-f]{64}$'),
    nome        text NOT NULL CHECK (nome ~ '^[a-z0-9][a-z0-9-]{0,31}$'),
    tipo        text NOT NULL CHECK (tipo IN ('produto', 'leitura', 'operacao')),
    perfis      text[] NOT NULL DEFAULT '{}',
    webhook     text NOT NULL DEFAULT '',
    criada_em   timestamptz NOT NULL DEFAULT now(),
    expira_em   timestamptz,
    revogada_em timestamptz
);
CREATE INDEX cliente_nome ON cliente (nome);

CREATE TABLE chamada (
    id                text PRIMARY KEY,
    cliente           text NOT NULL,
    perfil            text NOT NULL,
    versao            text NOT NULL,
    modelo            text NOT NULL DEFAULT '',
    tentativas        jsonb NOT NULL DEFAULT '[]',
    inicio            timestamptz NOT NULL,
    primeiro_token_ms bigint,
    total_ms          bigint NOT NULL,
    tokens_entrada    integer,
    tokens_saida      integer,
    tokens_cache      integer,
    tokens_estimados  boolean NOT NULL,
    resultado         text NOT NULL,
    custo_usd         numeric(12, 6),
    custo_situacao    text NOT NULL DEFAULT '',
    canario           boolean NOT NULL,
    origem            text NOT NULL
);
CREATE INDEX chamada_inicio ON chamada (inicio);

CREATE TABLE feedback (
    chamada_id text PRIMARY KEY REFERENCES chamada (id) ON DELETE CASCADE,
    util       boolean NOT NULL,
    criado_em  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX feedback_criado ON feedback (criado_em);

CREATE TABLE cota (
    cliente text NOT NULL,
    perfil  text NOT NULL,
    mes     text NOT NULL CHECK (mes ~ '^\d{4}-\d{2}$'),
    tokens  bigint NOT NULL,
    PRIMARY KEY (cliente, perfil, mes)
);
