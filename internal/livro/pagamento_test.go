package livro_test

import (
	"errors"
	"math/big"
	"sync"
	"testing"

	"github.com/arthurhrc/pacioli/internal/livro"
	"github.com/arthurhrc/pacioli/internal/rede"
)

var ana = rede.Endereco{0xa4}

func TestPedirPagamento(t *testing.T) {
	l, _, _, b1 := comPagamento(t)
	pedir := func(id string, valor int64) error {
		return l.Pedir(t.Context(), id, "A1", ana, big.NewInt(valor))
	}
	if err := pedir("P1", 40); !errors.Is(err, livro.ErrSaldo) {
		t.Fatalf("pagou com dinheiro ainda não definitivo: %v", err)
	}
	if err := l.Finalizar(t.Context(), ponta(b1), 1); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		id    string
		valor int64
		erro  error
	}{{"P1", 40, nil}, {"P1", 40, nil}, {"P1", 41, livro.ErrPagamento}, {"P2", 61, livro.ErrSaldo}, {"P2", 60, nil}, {"P3", 1, livro.ErrSaldo}} {
		if err := pedir(c.id, c.valor); !errors.Is(err, c.erro) {
			t.Errorf("pedir %s de %d: %v, esperado %v", c.id, c.valor, err, c.erro)
		}
	}
	saldos(t, l, -100, 0, 0)
}

func TestPedidosAoMesmoTempoNaoPassamDoSaldo(t *testing.T) {
	l, _, _, b1 := comPagamento(t)
	if err := l.Finalizar(t.Context(), ponta(b1), 1); err != nil {
		t.Fatal(err)
	}
	erros := make([]error, 6)
	var wg sync.WaitGroup
	for i := range erros {
		wg.Go(func() { erros[i] = l.Pedir(t.Context(), string(rune('a'+i)), "A1", ana, big.NewInt(40)) })
	}
	wg.Wait()
	aceitos := 0
	for _, err := range erros {
		if err == nil {
			aceitos++
		} else if !errors.Is(err, livro.ErrSaldo) {
			t.Error(err)
		}
	}
	if aceitos != 2 {
		t.Errorf("aceitou %d pagamentos de 40 com 100 de saldo", aceitos)
	}
	saldos(t, l, -100, 0, 20)
}

func TestNumerarNaoRepeteNonce(t *testing.T) {
	l, _, _, b1 := comPagamento(t)
	if err := errors.Join(l.Finalizar(t.Context(), ponta(b1), 1),
		l.Pedir(t.Context(), "P1", "A1", ana, big.NewInt(10)),
		l.Pedir(t.Context(), "P2", "A1", ana, big.NewInt(10))); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		id               string
		minimo, esperado uint64
	}{{"P1", 7, 7}, {"P2", 7, 8}, {"P1", 7, 9}, {"P1", 3, 3}} {
		if n, err := l.Numerar(t.Context(), c.id, c.minimo); err != nil || n != c.esperado {
			t.Errorf("numerar %s a partir de %d: %d %v, esperado %d", c.id, c.minimo, n, err, c.esperado)
		}
	}
}
