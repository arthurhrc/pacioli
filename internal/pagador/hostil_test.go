package pagador

import (
	"context"
	"math/big"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/arthurhrc/pacioli/internal/apoio"
	"github.com/arthurhrc/pacioli/internal/hostil"
	"github.com/arthurhrc/pacioli/internal/ingenua"
	"github.com/arthurhrc/pacioli/internal/vigia"
	"github.com/jackc/pgx/v5/pgxpool"
)

var urlBD string

func TestMain(m *testing.M) { apoio.Rodar(m, &urlBD) }

// montar deixa o pedido A1 com 100 creditados e um pagamento de 40 reservado.
func montar(bd *pgxpool.Pool, estragar func(*Pagador, *hostil.Rede)) hostil.Montar {
	return func(ctx context.Context, r *hostil.Rede) (s hostil.Sistema, err error) {
		l, err := apoio.LivroZerado(ctx, bd, hostil.Destino)
		if err != nil {
			return s, err
		}
		v := &vigia.Vigia{No: r, Livro: l, Token: hostil.Token, Cofre: hostil.Cofre, MinConfirmacoes: 3}
		r.Minerar(1)
		for range 4 {
			r.Minerar(0)
		}
		if err := v.Passo(ctx); err != nil {
			return s, err
		}
		if err := l.Pedir(ctx, "P1", "A1", hostil.Ana, big.NewInt(40)); err != nil {
			return s, err
		}
		l.Interromper = r.Commit
		relogio := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
		p := &Pagador{
			No: r, Livro: l, Chave: hostil.Assinador{R: r}, Cofre: hostil.Cofre, Token: hostil.Token, Cadeia: 1,
			Paciencia: 2 * time.Minute, TaxaTeto: 1 << 40, Agora: func() time.Time { return relogio },
		}
		estragar(p, r)
		return hostil.Sistema{
			Passo: func(ctx context.Context) error {
				relogio = relogio.Add(time.Minute)
				if err := v.Passo(ctx); err != nil {
					return err
				}
				return p.Passo(ctx)
			},
			Conferir: hostil.ConferirPagamento(r, 40, func(ctx context.Context) (bool, error) {
				x, err := l.Pagamento(ctx, "P1")
				if err != nil {
					return false, err
				}
				return x.Estado == "pago", nil
			}),
		}, nil
	}
}

func explorar(t *testing.T, falhas int, estragar func(*Pagador, *hostil.Rede), basta func(*hostil.Resultado) bool) *hostil.Exploracao {
	t.Helper()
	trabalhadores := make([]hostil.Montar, runtime.NumCPU())
	for i := range trabalhadores {
		_, bd := apoio.Livro(t, urlBD)
		trabalhadores[i] = montar(bd, estragar)
	}
	x, err := hostil.Explorar(t.Context(), hostil.Saida, trabalhadores, falhas, basta)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d execuções, %d tipos de quebra", x.Execucoes, len(x.Achados))
	for _, a := range x.Achados[:min(4, len(x.Achados))] {
		t.Logf("%s: %s", a.Plano, a.Quebra)
	}
	return x
}

func TestNoHostilNaoFazPagarErrado(t *testing.T) {
	falhas := 1
	if n, err := strconv.Atoi(os.Getenv("PACIOLI_FALHAS")); err == nil {
		falhas = n
	}
	x := explorar(t, falhas, func(*Pagador, *hostil.Rede) {}, nil)
	for _, a := range x.Achados[:min(5, len(x.Achados))] {
		t.Errorf("%s: %s\n%s", a.Plano, a.Quebra, strings.Join(a.Eventos, "\n"))
	}
}

func TestAExploracaoAchaDefesaRetirada(t *testing.T) {
	for _, c := range []struct {
		nome     string
		estragar func(*Pagador, *hostil.Rede)
		quebra   string
		falhas   int
	}{
		{"sem a trava do contrato", func(_ *Pagador, r *hostil.Rede) { r.SemTrava = true }, "pagou 80 no lugar de 40", 2},
		{"sem substituir por taxa maior", func(p *Pagador, _ *hostil.Rede) { p.semSubstituir = true }, "não terminou o pagamento, com 0 na rede", 1},
		{"sem trocar de nonce", func(p *Pagador, _ *hostil.Rede) { p.semRenumerar = true }, "não terminou o pagamento, com 0 na rede", 1},
	} {
		t.Run(c.nome, func(t *testing.T) {
			procurada := func(a *hostil.Resultado) bool { return a.Quebra == c.quebra }
			if x := explorar(t, c.falhas, c.estragar, procurada); !slices.ContainsFunc(x.Achados, procurada) {
				t.Errorf("a exploração não achou %q", c.quebra)
			}
		})
	}
}

func TestIngenuoPagaEmDobroComUmaFalha(t *testing.T) {
	x, err := hostil.Explorar(t.Context(), hostil.Saida, []hostil.Montar{func(_ context.Context, r *hostil.Rede) (hostil.Sistema, error) {
		p := &ingenua.Pagador{No: r, Conta: hostil.Operador, Montar: func(n uint64) []byte {
			return r.TransferenciaDireta(n, hostil.Ana, 40)
		}}
		return hostil.Sistema{Passo: p.Passo, Conferir: func(_ context.Context, fim bool) (string, string, error) {
			quebra := ""
			if pago := r.Pago().Int64(); pago > 40 || fim && pago != 40 {
				quebra = "pagou " + r.Pago().String() + " no lugar de 40"
			}
			return "na rede " + r.Pago().String(), quebra, nil
		}}, nil
	}}, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"pagou 80 no lugar de 40", "pagou 0 no lugar de 40"} {
		if !slices.ContainsFunc(x.Achados, func(a *hostil.Resultado) bool { return a.Quebra == q }) {
			t.Errorf("deveria haver %q", q)
		}
	}
	for _, a := range x.Achados {
		t.Logf("%s: %s", a.Plano, a.Quebra)
	}
}
