// Package livro guarda a cadeia conhecida e o livro-razão no PostgreSQL.
//
// Na entrada são três contas: "rede" é o que a cadeia mostra nos endereços de depósito,
// "a_confirmar:<pedido>" é o que ainda pode sumir e "pedido:<pedido>" é o
// crédito definitivo. Toda transação soma zero.
package livro

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"math/big"

	"github.com/arthurhrc/pacioli/internal/rede"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed esquema.sql
var esquema string

var (
	// ErrPonta indica que outro processo avançou o livro. Basta tentar de novo.
	ErrPonta = errors.New("a ponta do livro mudou")
	// ErrFinalidade pede uma pessoa: a rede desfez algo dado como definitivo.
	ErrFinalidade = errors.New("a rede desfez um bloco já tratado como definitivo")
	ErrPedido     = errors.New("pedido já existe com outros dados")
)

type Livro struct {
	bd *pgxpool.Pool
	// Interromper simula uma queda em volta do commit. Só os testes usam.
	Interromper func(momento string) error
}

// Novo usa um banco cujo esquema já foi criado por Abrir.
func Novo(bd *pgxpool.Pool) *Livro { return &Livro{bd: bd} }

// Abrir cria o esquema, se ainda não existe.
func Abrir(ctx context.Context, bd *pgxpool.Pool) (*Livro, error) {
	err := pgx.BeginFunc(ctx, bd, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('pacioli:esquema'))`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, esquema)
		return err
	})
	return Novo(bd), err
}

// gravar roda f em uma transação e garante um só escritor por vez no livro.
func (l *Livro) gravar(ctx context.Context, f func(pgx.Tx) error) error {
	tx, err := l.bd.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext(current_schema() || ':pacioli'))`); err != nil {
		return err
	}
	if err := f(tx); err != nil {
		return err
	}
	if l.Interromper != nil {
		if err := l.Interromper("antes"); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if l.Interromper != nil {
		return l.Interromper("depois")
	}
	return nil
}

// CriarPedido é idempotente: repetir com os mesmos dados não muda nada.
func (l *Livro) CriarPedido(ctx context.Context, id string, endereco rede.Endereco, valor *big.Int) error {
	var igual bool
	err := l.bd.QueryRow(ctx, `
		with novo as (
		  insert into pedido (id, endereco, valor) values ($1, $2, $3::numeric)
		  on conflict (id) do nothing returning true as igual)
		select igual from novo
		union all select endereco = $2 and valor = $3::numeric from pedido where id = $1
		limit 1`, id, endereco[:], valor.String()).Scan(&igual)
	if err == nil && !igual {
		return ErrPedido
	}
	return err
}

type Ponta struct {
	Numero uint64
	Hash   rede.Hash
}

const buscaBloco = `select numero, hash from bloco `

func lerPonta(l pgx.Row) (*Ponta, error) {
	var p Ponta
	var h []byte
	err := l.Scan(&p.Numero, &h)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	copy(p.Hash[:], h)
	return &p, err
}

// Ponta devolve o último bloco aplicado, ou nil se o livro está vazio.
func (l *Livro) Ponta(ctx context.Context) (*Ponta, error) {
	return lerPonta(l.bd.QueryRow(ctx, buscaBloco+`order by numero desc limit 1`))
}

func (l *Livro) Bloco(ctx context.Context, n uint64) (*Ponta, error) {
	return lerPonta(l.bd.QueryRow(ctx, buscaBloco+`where numero = $1`, n))
}

func conferirPonta(ctx context.Context, tx pgx.Tx, esperada *Ponta) error {
	p, err := lerPonta(tx.QueryRow(ctx, buscaBloco+`order by numero desc limit 1`))
	if err != nil {
		return err
	}
	if (p == nil) != (esperada == nil) || p != nil && *p != *esperada {
		return ErrPonta
	}
	return nil
}

// Aplicar grava o bloco com os depósitos e as saídas dele de uma vez, em cima da
// ponta dada.
func (l *Livro) Aplicar(ctx context.Context, ponta *Ponta, b *rede.Bloco, token rede.Endereco, ts []rede.Transferencia, saidas []rede.Saida) error {
	return l.gravar(ctx, func(tx pgx.Tx) error {
		if err := conferirPonta(ctx, tx, ponta); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `insert into bloco (numero, hash, pai) values ($1, $2, $3)`, b.Numero, b.Hash[:], b.Pai[:]); err != nil {
			return err
		}
		for _, t := range ts {
			if t.Valor.Sign() == 0 {
				continue
			}
			var id int64
			var pedido string
			err := tx.QueryRow(ctx, `
				insert into deposito (pedido_id, bloco_numero, bloco_hash, indice, tx, valor)
				select id, $2, $3, $4, $5, $6::numeric from pedido where endereco = $1
				returning id, pedido_id`,
				t.Para[:], b.Numero, b.Hash[:], t.Indice, t.Tx[:], t.Valor.String()).Scan(&id, &pedido)
			if errors.Is(err, pgx.ErrNoRows) {
				continue // transferência para um endereço que não é nosso
			}
			if err != nil {
				return err
			}
			if err := lancar(ctx, tx, "deposito", id, "visto", "rede", "a_confirmar:"+pedido, t.Valor.String()); err != nil {
				return err
			}
		}
		return marcarSaidas(ctx, tx, b, token, saidas)
	})
}

// lancar move o valor da conta "de" para a conta "para". O motivo é "deposito"
// ou "pagamento", com o número da linha correspondente.
func lancar(ctx context.Context, tx pgx.Tx, motivo string, linha int64, tipo, de, para, valor string) error {
	_, err := tx.Exec(ctx, `
		with t as (insert into transacao (`+motivo+`, tipo) values ($1, $2) returning id)
		insert into lancamento (transacao_id, conta, valor)
		select id, $3::text, -($5::numeric) from t union all select id, $4::text, $5::numeric from t`,
		linha, tipo, de, para, valor)
	return err
}

type aberto struct {
	id            int64
	pedido, valor string
}

func mudarEstado(ctx context.Context, tx pgx.Tx, estado, onde string, n uint64) ([]aberto, error) {
	linhas, err := tx.Query(ctx, `update deposito set estado = $1 where estado = 'visto' and bloco_numero `+onde+` $2
		returning id, pedido_id, valor::text`, estado, n)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(linhas, func(r pgx.CollectableRow) (a aberto, err error) {
		err = r.Scan(&a.id, &a.pedido, &a.valor)
		return
	})
}

// Desfazer volta a cadeia até o ancestral e estorna o que estava acima dele.
func (l *Livro) Desfazer(ctx context.Context, ponta, ancestral *Ponta) error {
	return l.gravar(ctx, func(tx pgx.Tx) error {
		if err := conferirPonta(ctx, tx, ponta); err != nil {
			return err
		}
		var definitivos int
		if err := tx.QueryRow(ctx, `select count(*) from deposito where estado = 'definitivo' and bloco_numero > $1`, ancestral.Numero).Scan(&definitivos); err != nil {
			return err
		}
		if definitivos > 0 {
			return fmt.Errorf("%w: %d depósitos acima do bloco %d", ErrFinalidade, definitivos, ancestral.Numero)
		}
		desfeitos, err := mudarEstado(ctx, tx, "desfeito", ">", ancestral.Numero)
		if err != nil {
			return err
		}
		for _, d := range desfeitos {
			if err := lancar(ctx, tx, "deposito", d.id, "desfeito", "a_confirmar:"+d.pedido, "rede", d.valor); err != nil {
				return err
			}
		}
		if err := desfazerSaidas(ctx, tx, ancestral.Numero); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `delete from bloco where numero > $1`, ancestral.Numero)
		return err
	})
}

// Finalizar credita de vez o que está até o bloco n.
func (l *Livro) Finalizar(ctx context.Context, ponta *Ponta, n uint64) error {
	var pendente bool
	err := l.bd.QueryRow(ctx, `select exists (select from deposito where estado = 'visto' and bloco_numero <= $1)
		or exists (select from pagamento where estado = 'aberto' and bloco_numero <= $1)`, n).Scan(&pendente)
	if err != nil || !pendente {
		return err
	}
	return l.gravar(ctx, func(tx pgx.Tx) error {
		if err := conferirPonta(ctx, tx, ponta); err != nil {
			return err
		}
		prontos, err := mudarEstado(ctx, tx, "definitivo", "<=", n)
		if err != nil {
			return err
		}
		for _, d := range prontos {
			if err := lancar(ctx, tx, "deposito", d.id, "definitivo", "a_confirmar:"+d.pedido, "pedido:"+d.pedido, d.valor); err != nil {
				return err
			}
		}
		return finalizarSaidas(ctx, tx, n)
	})
}

// Saldo soma os lançamentos de uma conta.
func (l *Livro) Saldo(ctx context.Context, conta string) (*big.Int, error) {
	var s string
	if err := l.bd.QueryRow(ctx, `select coalesce(sum(valor), 0)::text from lancamento where conta = $1`, conta).Scan(&s); err != nil {
		return nil, err
	}
	n, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return nil, fmt.Errorf("saldo ilegível: %q", s)
	}
	return n, nil
}

type Deposito struct {
	Bloco        uint64 `json:"bloco"`
	Tx           string `json:"tx"`
	Valor        string `json:"valor"`
	Estado       string `json:"estado"`
	Confirmacoes uint64 `json:"confirmacoes"`
}

type Pedido struct {
	ID         string     `json:"id"`
	Endereco   string     `json:"endereco"`
	Valor      string     `json:"valor"`
	AConfirmar string     `json:"aConfirmar"`
	Creditado  string     `json:"creditado"`
	Pago       bool       `json:"pago"`
	Depositos  []Deposito `json:"depositos"`
}

// Pedido devolve nil sem erro quando o pedido não existe.
func (l *Livro) Pedido(ctx context.Context, id string) (*Pedido, error) {
	p := &Pedido{ID: id, Depositos: []Deposito{}}
	err := l.bd.QueryRow(ctx, `
		select '0x' || encode(endereco, 'hex'), p.valor::text, s.a_confirmar::text, s.creditado::text, s.creditado >= p.valor
		from pedido p, lateral (
		  select coalesce(sum(valor) filter (where conta = 'a_confirmar:' || p.id), 0) a_confirmar,
		         coalesce(sum(valor) filter (where conta = 'pedido:' || p.id), 0) creditado
		  from lancamento where conta in ('a_confirmar:' || p.id, 'pedido:' || p.id)) s
		where p.id = $1`, id).Scan(&p.Endereco, &p.Valor, &p.AConfirmar, &p.Creditado, &p.Pago)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	linhas, err := l.bd.Query(ctx, `
		select bloco_numero, '0x' || encode(tx, 'hex'), valor::text, estado,
		       case when estado = 'desfeito' then 0 else greatest(0, (select max(numero) from bloco) - bloco_numero + 1) end
		from deposito where pedido_id = $1 order by id`, id)
	if err != nil {
		return nil, err
	}
	p.Depositos, err = pgx.AppendRows(p.Depositos, linhas, pgx.RowToStructByPos[Deposito])
	return p, err
}
