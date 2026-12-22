create table if not exists pedido (
  id        text primary key check (id <> ''),
  endereco  bytea not null unique check (length(endereco) = 20),
  valor     numeric(78) not null check (valor > 0),
  criado_em timestamptz not null default now()
);

-- A cadeia que o Pacioli considera atual. Só esta tabela perde linhas.
create table if not exists bloco (
  numero bigint primary key,
  hash   bytea not null unique,
  pai    bytea not null
);

-- Cada linha é uma inclusão em um bloco. A mesma transação pode voltar em outro
-- bloco, ou até no mesmo se a rede desistir da troca, e vira outra linha.
create table if not exists deposito (
  id           bigserial primary key,
  pedido_id    text not null references pedido,
  bloco_numero bigint not null,
  bloco_hash   bytea not null,
  indice       int not null,
  tx           bytea not null,
  valor        numeric(78) not null check (valor > 0),
  estado       text not null default 'visto' check (estado in ('visto', 'definitivo', 'desfeito'))
);
create unique index if not exists deposito_vivo on deposito (bloco_hash, indice) where estado <> 'desfeito';
create index if not exists deposito_aberto on deposito (bloco_numero) where estado = 'visto';
create index if not exists deposito_pedido on deposito (pedido_id);

create table if not exists pagamento (
  serie        bigserial primary key,
  id           text not null unique check (id <> ''),
  chave        bytea not null unique,
  origem       text not null references pedido,
  destino      bytea not null check (length(destino) = 20),
  valor        numeric(78) not null check (valor > 0),
  acao         text not null default 'pagar' check (acao in ('pagar', 'cancelar')),
  estado       text not null default 'aberto' check (estado in ('aberto', 'pago', 'cancelado')),
  nonce        bigint,
  -- Onde a rede mostrou o fim do pagamento, enquanto ainda pode mudar.
  bloco_numero bigint,
  resultado    text check (resultado in ('pago', 'cancelado')),
  criado_em    timestamptz not null default now(),
  check ((bloco_numero is null) = (resultado is null))
);
create unique index if not exists pagamento_nonce on pagamento (nonce) where estado = 'aberto';

-- Toda transação assinada fica gravada antes de ser enviada.
create table if not exists tentativa (
  ordem       bigserial primary key,
  hash        bytea not null unique,
  pagamento   bigint not null references pagamento,
  nonce       bigint not null,
  cancela     boolean not null,
  gas         bigint not null,
  gorjeta     bigint not null,
  taxa_maxima bigint not null,
  crua        bytea not null,
  criada_em   timestamptz not null
);
create index if not exists tentativa_pagamento on tentativa (pagamento, nonce);

create table if not exists transacao (
  id        bigserial primary key,
  deposito  bigint references deposito,
  pagamento bigint references pagamento,
  tipo      text not null,
  criada_em timestamptz not null default now(),
  unique (deposito, tipo),
  unique (pagamento, tipo),
  check (deposito is not null and pagamento is null and tipo in ('visto', 'definitivo', 'desfeito')
      or deposito is null and pagamento is not null and tipo in ('reservado', 'pago', 'cancelado'))
);

create table if not exists lancamento (
  transacao_id bigint not null references transacao,
  conta        text not null,
  valor        numeric(78) not null check (valor <> 0),
  primary key (transacao_id, conta)
);
create index if not exists lancamento_conta on lancamento (conta);

create or replace function livro_nao_muda() returns trigger language plpgsql as $$
begin
  raise exception 'o livro só aceita lançamentos novos';
end $$;
create or replace trigger transacao_fixa before update or delete on transacao
  for each row execute function livro_nao_muda();
create or replace trigger lancamento_fixo before update or delete on lancamento
  for each row execute function livro_nao_muda();

create or replace function livro_soma_zero() returns trigger language plpgsql as $$
begin
  if (select sum(valor) from lancamento where transacao_id = new.transacao_id) <> 0 then
    raise exception 'a transação % não soma zero', new.transacao_id;
  end if;
  return null;
end $$;
drop trigger if exists lancamento_soma_zero on lancamento;
create constraint trigger lancamento_soma_zero after insert on lancamento
  deferrable initially deferred for each row execute function livro_soma_zero();
