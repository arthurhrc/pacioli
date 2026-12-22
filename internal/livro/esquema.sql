create table if not exists pedido (
  id        text primary key check (id <> ''),
  endereco  bytea not null unique check (length(endereco) = 20),
  valor     numeric(78) not null check (valor > 0),
  criado_em timestamptz not null default now()
);

-- A cadeia que o Lastro considera atual. Só esta tabela perde linhas.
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

create table if not exists transacao (
  id          bigserial primary key,
  deposito_id bigint not null references deposito,
  tipo        text not null check (tipo in ('visto', 'definitivo', 'desfeito')),
  criada_em   timestamptz not null default now(),
  unique (deposito_id, tipo)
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
