package livro_test

import (
	"errors"
	"math/big"
	"strings"
	"sync"
	"testing"

	"github.com/arthurhrc/pacioli/internal/apoio"
	"github.com/arthurhrc/pacioli/internal/livro"
	"github.com/arthurhrc/pacioli/internal/rede"
	"github.com/jackc/pgx/v5/pgxpool"
)

var urlBD string

func TestMain(m *testing.M) { apoio.Rodar(m, &urlBD) }

var destino = rede.Endereco{7}

func bloco(n uint64, ramo byte, pai *livro.Ponta) *rede.Bloco {
	b := &rede.Bloco{Numero: n, Hash: rede.Hash{ramo, byte(n)}}
	if pai != nil {
		b.Pai = pai.Hash
	}
	return b
}

func ponta(b *rede.Bloco) *livro.Ponta { return &livro.Ponta{Numero: b.Numero, Hash: b.Hash} }

func pagamento(v int64) []rede.Transferencia {
	return []rede.Transferencia{{Para: destino, Valor: big.NewInt(v)}}
}

// comPagamento devolve um livro com o bloco 0 e um pagamento de 100 no bloco 1.
func comPagamento(t *testing.T) (*livro.Livro, *pgxpool.Pool, *livro.Ponta, *rede.Bloco) {
	t.Helper()
	l, bd := apoio.Livro(t, urlBD)
	b0 := bloco(0, 'a', nil)
	b1 := bloco(1, 'a', ponta(b0))
	if err := errors.Join(
		l.CriarPedido(t.Context(), "A1", destino, big.NewInt(100)),
		l.Aplicar(t.Context(), nil, b0, rede.Endereco{}, nil, nil),
		l.Aplicar(t.Context(), ponta(b0), b1, rede.Endereco{}, pagamento(100), nil),
	); err != nil {
		t.Fatal(err)
	}
	return l, bd, ponta(b0), b1
}

func saldos(t *testing.T, l *livro.Livro, esperado ...int64) {
	t.Helper()
	for i, conta := range []string{"rede", "a_confirmar:A1", "pedido:A1"} {
		s, err := l.Saldo(t.Context(), conta)
		if err != nil {
			t.Fatal(err)
		}
		if s.Int64() != esperado[i] {
			t.Errorf("%s = %s, esperado %d", conta, s, esperado[i])
		}
	}
}

func TestLivroNaoAceitaMudanca(t *testing.T) {
	l, bd, _, _ := comPagamento(t)
	for _, sql := range []string{
		`update lancamento set valor = 1`, `delete from lancamento`,
		`update transacao set tipo = 'definitivo'`, `delete from transacao`,
		`insert into lancamento select id, 'pedido:A1', 5 from transacao`,
	} {
		if _, err := bd.Exec(t.Context(), sql); err == nil {
			t.Errorf("aceitou: %s", sql)
		} else if !strings.Contains(err.Error(), "livro") && !strings.Contains(err.Error(), "soma zero") {
			t.Errorf("%s: erro inesperado %v", sql, err)
		}
	}
	saldos(t, l, -100, 100, 0)
}

// A rede troca o bloco 1 e depois desiste da troca. A mesma inclusão volta.
func TestReorganizacaoQueVoltaAtras(t *testing.T) {
	l, _, p0, a1 := comPagamento(t)
	b1 := bloco(1, 'b', p0)
	if err := errors.Join(
		l.Desfazer(t.Context(), ponta(a1), p0),
		l.Aplicar(t.Context(), p0, b1, rede.Endereco{}, nil, nil),
	); err != nil {
		t.Fatal(err)
	}
	saldos(t, l, 0, 0, 0)
	if err := errors.Join(
		l.Desfazer(t.Context(), ponta(b1), p0),
		l.Aplicar(t.Context(), p0, a1, rede.Endereco{}, pagamento(100), nil),
		l.Finalizar(t.Context(), ponta(a1), 1),
		l.Finalizar(t.Context(), ponta(a1), 1),
	); err != nil {
		t.Fatal(err)
	}
	saldos(t, l, -100, 0, 100)
}

func TestDefinitivoNaoEDesfeito(t *testing.T) {
	l, _, p0, a1 := comPagamento(t)
	if err := l.Finalizar(t.Context(), ponta(a1), 1); err != nil {
		t.Fatal(err)
	}
	if err := l.Desfazer(t.Context(), ponta(a1), p0); !errors.Is(err, livro.ErrFinalidade) {
		t.Fatalf("erro %v", err)
	}
	saldos(t, l, -100, 0, 100)
}

func TestDoisProcessosAoMesmoTempo(t *testing.T) {
	l, _, _, a1 := comPagamento(t)
	b2 := bloco(2, 'a', ponta(a1))
	erros := make([]error, 8)
	var wg sync.WaitGroup
	for i := range erros {
		wg.Go(func() { erros[i] = l.Aplicar(t.Context(), ponta(a1), b2, rede.Endereco{}, pagamento(50), nil) })
	}
	wg.Wait()
	venceu := 0
	for _, err := range erros {
		if err == nil {
			venceu++
		} else if !errors.Is(err, livro.ErrPonta) {
			t.Error(err)
		}
	}
	if venceu != 1 {
		t.Errorf("%d processos aplicaram o mesmo bloco", venceu)
	}
	saldos(t, l, -150, 150, 0)
}

func TestValorDe256Bits(t *testing.T) {
	l, _ := apoio.Livro(t, urlBD)
	maximo := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	b0 := bloco(0, 'a', nil)
	if err := errors.Join(
		l.CriarPedido(t.Context(), "A1", destino, maximo),
		l.Aplicar(t.Context(), nil, b0, rede.Endereco{}, []rede.Transferencia{{Para: destino, Valor: maximo}}, nil),
		l.Finalizar(t.Context(), ponta(b0), 0),
	); err != nil {
		t.Fatal(err)
	}
	p, err := l.Pedido(t.Context(), "A1")
	if err != nil || p.Creditado != maximo.String() || !p.Pago {
		t.Fatalf("%+v %v", p, err)
	}
}
