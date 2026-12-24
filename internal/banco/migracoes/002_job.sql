CREATE TABLE job (
    id             text PRIMARY KEY,
    cliente        text NOT NULL,
    perfil         text NOT NULL,
    situacao       text NOT NULL DEFAULT 'fila'
                   CHECK (situacao IN ('fila', 'executando', 'concluido', 'falhou')),
    -- posse sobe a cada vez que um trabalhador assume; só grava quem tem o número atual.
    posse          bigint NOT NULL DEFAULT 0,
    tentativas     integer NOT NULL DEFAULT 0,
    max_tentativas integer NOT NULL CHECK (max_tentativas BETWEEN 1 AND 20),
    entrada        jsonb,
    esquema        jsonb,
    -- tamanho da entrada em bytes, para o teto por cliente sem reler o texto.
    tamanho        integer NOT NULL,
    idempotencia   text,
    entrada_hash   text,
    criado_em      timestamptz NOT NULL DEFAULT now(),
    disponivel_em  timestamptz NOT NULL DEFAULT now(),
    vence_em       timestamptz,
    terminado_em   timestamptz,
    chamada_id     text,
    modelo         text NOT NULL DEFAULT '',
    degradado      boolean NOT NULL DEFAULT false,
    motivo         text NOT NULL DEFAULT '',
    webhook        text NOT NULL DEFAULT 'sem_webhook'
                   CHECK (webhook IN ('sem_webhook', 'pendente', 'entregue', 'falhou')),
    UNIQUE (cliente, idempotencia),
    -- O banco garante a promessa: job terminado não tem mais o texto.
    CONSTRAINT job_sem_texto_no_fim CHECK (
        situacao IN ('fila', 'executando')
        OR (entrada IS NULL AND esquema IS NULL AND entrada_hash IS NULL)),
    CONSTRAINT job_ativo_tem_entrada CHECK (situacao NOT IN ('fila', 'executando') OR entrada IS NOT NULL)
);
CREATE INDEX job_pronto ON job (disponivel_em) WHERE situacao = 'fila';
CREATE INDEX job_ativo ON job (cliente) WHERE situacao IN ('fila', 'executando');
CREATE INDEX job_vencido ON job (vence_em) WHERE situacao = 'executando';
