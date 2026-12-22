package hostil

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"sync/atomic"
)

// Sistema é o que está sob teste. Ele guarda tudo fora da memória, ou assume o
// risco: depois de uma queda, Passo é chamado de novo como se nada houvesse.
type Sistema struct {
	Passo     func(context.Context) error
	Creditado func(context.Context) (*big.Int, error)
}

// Montar prepara um sistema zerado, ligado à rede dada. Cada trabalhador da
// exploração tem o seu.
type Montar func(context.Context, *Rede) (Sistema, error)

type Resultado struct {
	Plano   Plano
	Pontos  []Ponto
	Eventos []string
	// Quebra vazia significa que o crédito acompanhou a rede.
	Quebra string
}

var errBasta = errors.New("a busca achou o que queria")

type Exploracao struct {
	Execucoes int
	Achados   []*Resultado
}

// Executar roda o roteiro com as falhas do plano. O pagamento entra no bloco 2
// e as falhas podem acontecer enquanto ele amadurece; depois a rede se acalma.
func Executar(ctx context.Context, montar Montar, plano Plano) (*Resultado, error) {
	r := novaRede(plano)
	s, err := montar(ctx, r)
	if err != nil {
		return nil, err
	}
	quebra := ""
	passo := func() error {
		erroDoPasso := s.Passo(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c, err := s.Creditado(ctx)
		if err != nil {
			return err
		}
		naCadeia := r.NaCadeia()
		situacao := ""
		if erroDoPasso != nil {
			situacao = fmt.Sprintf(" (%v)", erroDoPasso)
		}
		r.anotar("passo: creditado %s, na rede %s%s", c, naCadeia, situacao)
		if quebra == "" && c.Cmp(naCadeia) > 0 {
			quebra = fmt.Sprintf("creditou %s com %s na rede", c, naCadeia)
		}
		return nil
	}
	for _, pagos := range []int{0, 1, 0, 0, 0} {
		r.minerar(pagos)
		r.anotar("bloco %d minerado%s", r.ponta().Numero, map[bool]string{true: ", com o pagamento"}[pagos > 0])
		if err := passo(); err != nil {
			return nil, err
		}
	}
	r.calma = true
	for range 8 {
		r.minerar(0)
		if err := passo(); err != nil {
			return nil, err
		}
	}
	if quebra == "" {
		c, err := s.Creditado(ctx)
		if err != nil {
			return nil, err
		}
		if n := r.NaCadeia(); c.Cmp(n) != 0 {
			quebra = fmt.Sprintf("terminou com %s creditado e %s na rede", c, n)
		}
	}
	if r.usadas != len(plano) {
		return nil, fmt.Errorf("o plano %s não se aplica: o sistema não passou por esses pontos", plano)
	}
	return &Resultado{Plano: plano, Pontos: r.Pontos, Eventos: r.Eventos, Quebra: quebra}, nil
}

// Explorar testa todos os planos do menor para o maior, então a primeira quebra
// de cada tipo usa o menor número de falhas. O que já quebrou não é estendido.
//
// Se basta não for nil, a busca termina assim que ele aceitar uma quebra.
func Explorar(ctx context.Context, trabalhadores []Montar, falhas int, basta func(*Resultado) bool) (*Exploracao, error) {
	limpo, err := Executar(ctx, trabalhadores[0], nil)
	if err != nil {
		return nil, err
	}
	if limpo.Quebra != "" {
		return nil, errors.New("quebra sem nenhuma falha: " + limpo.Quebra)
	}
	x := &Exploracao{Execucoes: 1}
	vistos := map[string]bool{}
	nivel := []*Resultado{limpo}
	for range falhas {
		resultados, err := rodarNivel(ctx, trabalhadores, expandir(nivel), basta)
		if err != nil {
			return nil, err
		}
		nivel = nivel[:0:0]
		for _, r := range resultados {
			if r == nil {
				continue // a busca terminou antes deste plano
			}
			x.Execucoes++
			if r.Quebra == "" {
				nivel = append(nivel, r)
			} else if tipo := tipoDe(r); !vistos[tipo] {
				vistos[tipo] = true
				x.Achados = append(x.Achados, r)
			}
			if basta != nil && r.Quebra != "" && basta(r) {
				return x, nil
			}
		}
	}
	return x, nil
}

// tipoDe agrupa quebras iguais causadas pelas mesmas falhas em outros pontos.
func tipoDe(r *Resultado) string {
	partes := []string{r.Quebra}
	for _, e := range r.Plano {
		partes = append(partes, string(e.Falha))
	}
	return strings.Join(partes, "|")
}

func expandir(nivel []*Resultado) []Plano {
	var planos []Plano
	for _, r := range nivel {
		ultimo := 0
		if len(r.Plano) > 0 {
			ultimo = r.Plano[len(r.Plano)-1].N
		}
		for i := ultimo; i < len(r.Pontos); i++ {
			for _, f := range r.Pontos[i].Opcoes {
				planos = append(planos, append(r.Plano[:len(r.Plano):len(r.Plano)], Escolha{i + 1, f}))
			}
		}
	}
	return planos
}

func rodarNivel(ctx context.Context, trabalhadores []Montar, planos []Plano, basta func(*Resultado) bool) ([]*Resultado, error) {
	ctx, cancelar := context.WithCancelCause(ctx)
	defer cancelar(nil)
	resultados := make([]*Resultado, len(planos))
	var proximo atomic.Int64
	var wg sync.WaitGroup
	for _, montar := range trabalhadores {
		wg.Go(func() {
			for ctx.Err() == nil {
				i := int(proximo.Add(1)) - 1
				if i >= len(planos) {
					return
				}
				r, err := Executar(ctx, montar, planos[i])
				if err != nil {
					cancelar(fmt.Errorf("plano %s: %w", planos[i], err))
					return
				}
				resultados[i] = r
				if basta != nil && r.Quebra != "" && basta(r) {
					cancelar(errBasta)
				}
			}
		})
	}
	wg.Wait()
	if err := context.Cause(ctx); err != nil && !errors.Is(err, errBasta) {
		return nil, err
	}
	return resultados, nil
}
