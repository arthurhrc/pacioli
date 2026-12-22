package vigia

import (
	"context"
	"math/big"
	"os"
	"runtime"
	"slices"
	"strconv"
	"testing"

	"github.com/arthurhrc/pacioli/internal/apoio"
	"github.com/arthurhrc/pacioli/internal/hostil"
	"github.com/arthurhrc/pacioli/internal/ingenua"
	"github.com/jackc/pgx/v5/pgxpool"
)

func montarPacioli(bd *pgxpool.Pool, estragar func(*Vigia)) hostil.Montar {
	return func(ctx context.Context, r *hostil.Rede) (hostil.Sistema, error) {
		l, err := apoio.LivroZerado(ctx, bd, hostil.Destino)
		if err != nil {
			return hostil.Sistema{}, err
		}
		l.Interromper = r.Commit
		v := &Vigia{No: r, Livro: l, Token: hostil.Token, MinConfirmacoes: 3}
		estragar(v)
		return hostil.Sistema{Passo: v.Passo, Conferir: hostil.ConferirCredito(r, func(ctx context.Context) (*big.Int, error) {
			return l.Saldo(ctx, "pedido:A1")
		})}, nil
	}
}

func explorar(t *testing.T, falhas int, estragar func(*Vigia), basta func(*hostil.Resultado) bool) *hostil.Exploracao {
	t.Helper()
	trabalhadores := make([]hostil.Montar, runtime.NumCPU())
	for i := range trabalhadores {
		_, bd := apoio.Livro(t, urlBD)
		trabalhadores[i] = montarPacioli(bd, estragar)
	}
	x, err := hostil.Explorar(t.Context(), hostil.Entrada, trabalhadores, falhas, basta)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d execuções, %d tipos de quebra", x.Execucoes, len(x.Achados))
	for _, a := range x.Achados[:min(3, len(x.Achados))] {
		t.Logf("%s: %s", a.Plano, a.Quebra)
	}
	return x
}

func TestNoHostilNaoEnganaOPacioli(t *testing.T) {
	// Uma falha por vez cabe em qualquer máquina. O CI combina duas.
	falhas := 1
	if n, err := strconv.Atoi(os.Getenv("PACIOLI_FALHAS")); err == nil {
		falhas = n
	}
	x := explorar(t, falhas, func(*Vigia) {}, nil)
	for _, a := range x.Achados {
		t.Errorf("%s: %s\n%q", a.Plano, a.Quebra, a.Eventos)
	}
}

// Sem estes, um "nenhuma quebra" não diria nada: cada defesa retirada precisa
// aparecer, e com o menor número de falhas.
func TestAExploracaoAchaDefesaRetirada(t *testing.T) {
	for _, c := range []struct {
		nome     string
		estragar func(*Vigia)
		falhas   []hostil.Falha
	}{
		{"sem conferir recibos", func(v *Vigia) { v.semProva = true }, []hostil.Falha{hostil.Omite}},
		{"sem conferir recibos", func(v *Vigia) { v.semProva = true }, []hostil.Falha{hostil.Repete}},
		{"sem mínimo de confirmações", func(v *Vigia) { v.semMinimo = true }, []hostil.Falha{hostil.FinalMentiroso, hostil.ReorgApaga}},
	} {
		t.Run(c.nome+"/"+string(c.falhas[0]), func(t *testing.T) {
			procurada := func(a *hostil.Resultado) bool {
				return slices.EqualFunc(a.Plano, c.falhas, func(e hostil.Escolha, f hostil.Falha) bool { return e.Falha == f })
			}
			x := explorar(t, len(c.falhas), c.estragar, procurada)
			if !slices.ContainsFunc(x.Achados, procurada) {
				t.Errorf("a exploração não achou %v", c.falhas)
			}
		})
	}
}

func TestIngenuaQuebraComUmaFalha(t *testing.T) {
	x, err := hostil.Explorar(t.Context(), hostil.Entrada, []hostil.Montar{func(_ context.Context, r *hostil.Rede) (hostil.Sistema, error) {
		l := &ingenua.Loja{No: r, Token: hostil.Token, Recebe: hostil.Destino}
		return hostil.Sistema{Passo: l.Passo, Conferir: hostil.ConferirCredito(r, l.Creditado)}, nil
	}}, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []hostil.Falha{hostil.ReorgApaga, hostil.ReorgAdia, hostil.Omite, hostil.Repete} {
		if !slices.ContainsFunc(x.Achados, func(a *hostil.Resultado) bool { return a.Plano[0].Falha == f }) {
			t.Errorf("deveria quebrar com %s", f)
		}
	}
}
