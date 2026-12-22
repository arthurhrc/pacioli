package livro

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/arthurhrc/pacioli/internal/rede"
	"github.com/jackc/pgx/v5"
)

// Uma saída usa mais uma conta, "a_pagar:<id>", para onde o saldo do pedido vai
// quando o pagamento é pedido. Ele só deixa essa conta quando a rede prova que
// o dinheiro saiu, ou que o pagamento foi cancelado.

var (
	ErrSaldo     = errors.New("saldo definitivo insuficiente")
	ErrPagamento = errors.New("pagamento já existe com outros dados")
	// ErrSaidaEstranha pede uma pessoa: saiu dinheiro que o livro não mandou sair.
	ErrSaidaEstranha = errors.New("a rede mostra uma saída que o livro não reconhece")
)

// ChaveDoPagamento é o id usado no contrato.
func ChaveDoPagamento(id string) rede.Hash { return rede.Keccak([]byte("pagamento:" + id)) }

// Pedir reserva o saldo de um pedido para pagar alguém. Repetir com os mesmos
// dados não muda nada.
func (l *Livro) Pedir(ctx context.Context, id, origem string, destino rede.Endereco, valor *big.Int) error {
	return l.gravar(ctx, func(tx pgx.Tx) error {
		var igual bool
		err := tx.QueryRow(ctx, `select origem = $2 and destino = $3 and valor = $4::numeric from pagamento where id = $1`,
			id, origem, destino[:], valor.String()).Scan(&igual)
		if err == nil && !igual {
			return ErrPagamento
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var cabe bool
		if err := tx.QueryRow(ctx, `select coalesce(sum(valor), 0) >= $2::numeric from lancamento where conta = 'pedido:' || $1::text`,
			origem, valor.String()).Scan(&cabe); err != nil {
			return err
		}
		if !cabe {
			return ErrSaldo
		}
		chave := ChaveDoPagamento(id)
		var serie int64
		if err := tx.QueryRow(ctx, `insert into pagamento (id, chave, origem, destino, valor) values ($1, $2, $3, $4, $5::numeric) returning serie`,
			id, chave[:], origem, destino[:], valor.String()).Scan(&serie); err != nil {
			return err
		}
		return lancar(ctx, tx, "pagamento", serie, "reservado", "pedido:"+origem, "a_pagar:"+id, valor.String())
	})
}

// Cancelar pede o cancelamento. Se o pagamento já estiver a caminho, vale o que
// a rede aceitar primeiro.
func (l *Livro) Cancelar(ctx context.Context, id string) (existe bool, err error) {
	t, err := l.bd.Exec(ctx, `update pagamento set acao = 'cancelar' where id = $1 and estado = 'aberto'`, id)
	return t.RowsAffected() > 0, err
}

type Tentativa struct {
	Hash                rede.Hash
	Cancela             bool
	Gas                 uint64
	Gorjeta, TaxaMaxima uint64
	Crua                []byte
	CriadaEm            time.Time
}

// Aberto é um pagamento que a rede ainda não mostrou.
type Aberto struct {
	ID      string
	Destino rede.Endereco
	Valor   *big.Int
	Cancela bool
	Nonce   *uint64
	// Ultima é a tentativa mais recente com o nonce atual, se houver.
	Ultima *Tentativa
}

// Abertos lista o que falta enviar, na ordem dos nonces, e todos os nonces em uso.
func (l *Livro) Abertos(ctx context.Context) (as []Aberto, emUso map[uint64]bool, err error) {
	linhas, err := l.bd.Query(ctx, `
		select p.id, p.destino, p.valor::text, p.acao = 'cancelar', p.nonce, p.bloco_numero is not null,
		       t.hash, t.cancela, t.gas, t.gorjeta, t.taxa_maxima, t.crua, t.criada_em
		from pagamento p left join lateral (
		  select * from tentativa where pagamento = p.serie and nonce = p.nonce order by ordem desc limit 1) t on true
		where p.estado = 'aberto' order by p.nonce nulls last, p.serie`)
	if err != nil {
		return nil, nil, err
	}
	defer linhas.Close()
	emUso = map[uint64]bool{}
	for linhas.Next() {
		var a Aberto
		var destino, hash, crua []byte
		var valor string
		var noBloco bool
		var cancela *bool
		var gas, gorjeta, taxa *uint64
		var criada *time.Time
		if err := linhas.Scan(&a.ID, &destino, &valor, &a.Cancela, &a.Nonce, &noBloco, &hash, &cancela, &gas, &gorjeta, &taxa, &crua, &criada); err != nil {
			return nil, nil, err
		}
		if a.Nonce != nil {
			emUso[*a.Nonce] = true
		}
		if noBloco {
			continue
		}
		copy(a.Destino[:], destino)
		a.Valor, _ = new(big.Int).SetString(valor, 10)
		if hash != nil {
			a.Ultima = &Tentativa{Cancela: *cancela, Gas: *gas, Gorjeta: *gorjeta, TaxaMaxima: *taxa, Crua: crua, CriadaEm: *criada}
			copy(a.Ultima.Hash[:], hash)
		}
		as = append(as, a)
	}
	return as, emUso, linhas.Err()
}

// Numerar dá ao pagamento o nonce pedido ou o próximo livre a partir dele.
// O nonce é gravado antes de existir uma transação que o use.
func (l *Livro) Numerar(ctx context.Context, id string, minimo uint64) (n uint64, err error) {
	err = l.gravar(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			update pagamento set nonce = (
			  select min(c) from (select $2::bigint c union select nonce + 1 from pagamento where nonce >= $2) x
			  where not exists (select from pagamento q where q.nonce = c and q.estado = 'aberto'))
			where id = $1 and estado = 'aberto' and bloco_numero is null returning nonce`, id, minimo).Scan(&n)
	})
	return
}

// Tentar grava a transação assinada antes do envio.
func (l *Livro) Tentar(ctx context.Context, id string, nonce uint64, t Tentativa) error {
	return l.gravar(ctx, func(tx pgx.Tx) error {
		c, err := tx.Exec(ctx, `
			insert into tentativa (hash, pagamento, nonce, cancela, gas, gorjeta, taxa_maxima, crua, criada_em)
			select $3, serie, $2, $4, $5, $6, $7, $8, $9 from pagamento where id = $1 and nonce = $2 and estado = 'aberto'
			on conflict (hash) do nothing`,
			id, nonce, t.Hash[:], t.Cancela, t.Gas, t.Gorjeta, t.TaxaMaxima, t.Crua, t.CriadaEm)
		if err == nil && c.RowsAffected() == 0 {
			return fmt.Errorf("pagamento %s mudou enquanto era assinado", id)
		}
		return err
	})
}

// marcarSaidas anota em que bloco cada pagamento apareceu.
func marcarSaidas(ctx context.Context, tx pgx.Tx, b *rede.Bloco, token rede.Endereco, saidas []rede.Saida) error {
	for _, s := range saidas {
		if !s.Cancelada && s.Token != token {
			return fmt.Errorf("%w: token %s no bloco %d", ErrSaidaEstranha, s.Token, b.Numero)
		}
		resultado, valor := "pago", ""
		if s.Cancelada {
			resultado = "cancelado"
		} else {
			valor = s.Valor.String()
		}
		c, err := tx.Exec(ctx, `
			update pagamento set bloco_numero = $2, resultado = $3
			where chave = $1 and estado = 'aberto' and bloco_numero is null
			  and ($3 = 'cancelado' or destino = $4 and valor = nullif($5, '')::numeric)`,
			s.ID[:], b.Numero, resultado, s.Para[:], valor)
		if err != nil {
			return err
		}
		if c.RowsAffected() != 1 {
			return fmt.Errorf("%w: %s no bloco %d", ErrSaidaEstranha, s.ID, b.Numero)
		}
	}
	return nil
}

func desfazerSaidas(ctx context.Context, tx pgx.Tx, ancestral uint64) error {
	var definitivos int
	if err := tx.QueryRow(ctx, `select count(*) from pagamento where estado <> 'aberto' and bloco_numero > $1`, ancestral).Scan(&definitivos); err != nil {
		return err
	}
	if definitivos > 0 {
		return fmt.Errorf("%w: %d pagamentos acima do bloco %d", ErrFinalidade, definitivos, ancestral)
	}
	_, err := tx.Exec(ctx, `update pagamento set bloco_numero = null, resultado = null where bloco_numero > $1`, ancestral)
	return err
}

func finalizarSaidas(ctx context.Context, tx pgx.Tx, n uint64) error {
	linhas, err := tx.Query(ctx, `update pagamento set estado = resultado where estado = 'aberto' and bloco_numero <= $1
		returning serie, id, origem, valor::text, estado`, n)
	if err != nil {
		return err
	}
	type saida struct {
		Serie                     int64
		ID, Origem, Valor, Estado string
	}
	prontas, err := pgx.CollectRows(linhas, pgx.RowToStructByPos[saida])
	if err != nil {
		return err
	}
	for _, s := range prontas {
		para := "rede"
		if s.Estado == "cancelado" {
			para = "pedido:" + s.Origem
		}
		if err := lancar(ctx, tx, "pagamento", s.Serie, s.Estado, "a_pagar:"+s.ID, para, s.Valor); err != nil {
			return err
		}
	}
	return nil
}

type Pagamento struct {
	ID         string  `json:"id"`
	Origem     string  `json:"origem"`
	Destino    string  `json:"destino"`
	Valor      string  `json:"valor"`
	Estado     string  `json:"estado"`
	Cancelando bool    `json:"cancelando"`
	Bloco      *uint64 `json:"bloco"`
	Tentativas int     `json:"tentativas"`
}

// Pagamento devolve nil sem erro quando não existe.
func (l *Livro) Pagamento(ctx context.Context, id string) (*Pagamento, error) {
	linhas, err := l.bd.Query(ctx, `
		select id, origem, '0x' || encode(destino, 'hex'), valor::text, estado, estado = 'aberto' and acao = 'cancelar', bloco_numero,
		       (select count(*) from tentativa where pagamento = serie)
		from pagamento where id = $1`, id)
	if err != nil {
		return nil, err
	}
	p, err := pgx.CollectExactlyOneRow(linhas, pgx.RowToAddrOfStructByPos[Pagamento])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return p, err
}
