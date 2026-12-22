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
	Passo func(context.Context) error
	// Conferir compara o sistema com a rede. Uma quebra vazia é sinal de que bate.
	Conferir func(ctx context.Context, fim bool) (resumo, quebra string, err error)
}

// Montar prepara um sistema zerado, ligado à rede dada. Cada trabalhador da
// exploração tem o seu. A rede está calma enquanto Montar executa.
type Montar func(context.Context, *Rede) (Sistema, error)

// Roteiro diz quantos pagamentos entram em cada bloco minerado sob falhas, e
// quantos blocos vazios vêm depois, com a rede já calma.
type Roteiro struct {
	Agitado []int
	Calmo   int
}

// Entrada põe um pagamento no segundo bloco e deixa as falhas acontecerem
// enquanto ele amadurece.
var Entrada = Roteiro{Agitado: []int{0, 1, 0, 0, 0}, Calmo: 8}

// Saida dá cinco blocos para o envio acontecer sob falhas.
var Saida = Roteiro{Agitado: []int{0, 0, 0, 0, 0}, Calmo: 20}

type Resultado struct {
	Plano   Plano
	Pontos  []Ponto
	Eventos []string
	// Quebra vazia significa que o sistema acompanhou a rede.
	Quebra string
}

type Exploracao struct {
	Execucoes int
	Achados   []*Resultado
}

var errBasta = errors.New("a busca achou o que queria")

// ConferirCredito exige que o crédito nunca passe do que está na rede e que, no
// fim, os dois sejam iguais.
func ConferirCredito(r *Rede, creditado func(context.Context) (*big.Int, error)) func(context.Context, bool) (string, string, error) {
	return func(ctx context.Context, fim bool) (resumo, quebra string, err error) {
		c, err := creditado(ctx)
		if err != nil {
			return "", "", err
		}
		n := r.NaCadeia()
		if c.Cmp(n) > 0 {
			quebra = fmt.Sprintf("creditou %s com %s na rede", c, n)
		} else if fim && c.Cmp(n) != 0 {
			quebra = fmt.Sprintf("terminou com %s creditado e %s na rede", c, n)
		}
		return fmt.Sprintf("creditado %s, na rede %s", c, n), quebra, nil
	}
}

// ConferirPagamento exige que a Ana nunca receba mais que o devido, que o sistema
// só dê por pago o que a rede mostra e que, no fim, ela tenha recebido.
func ConferirPagamento(r *Rede, devido int64, encerrado func(context.Context) (bool, error)) func(context.Context, bool) (string, string, error) {
	return func(ctx context.Context, fim bool) (resumo, quebra string, err error) {
		ok, err := encerrado(ctx)
		if err != nil {
			return "", "", err
		}
		p := r.Pago().Int64()
		switch {
		case p > devido:
			quebra = fmt.Sprintf("pagou %d no lugar de %d", p, devido)
		case ok && p != devido:
			quebra = fmt.Sprintf("deu por pago com %d na rede", p)
		case fim && !ok:
			quebra = fmt.Sprintf("não terminou o pagamento, com %d na rede", p)
		}
		return fmt.Sprintf("encerrado %v, na rede %d", ok, p), quebra, nil
	}
}

// Executar roda o roteiro com as falhas do plano.
func Executar(ctx context.Context, rot Roteiro, montar Montar, plano Plano) (*Resultado, error) {
	r := novaRede(plano)
	s, err := montar(ctx, r)
	if err != nil {
		return nil, err
	}
	r.Eventos, r.calma = nil, false
	quebra := ""
	rodada := func(pagos int, fim bool) error {
		r.minerar(pagos)
		r.anotar("bloco %d minerado", r.ponta().Numero)
		erroDoPasso := s.Passo(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		resumo, q, err := s.Conferir(ctx, fim)
		if err != nil {
			return err
		}
		if erroDoPasso != nil {
			resumo += fmt.Sprintf(" (%v)", erroDoPasso)
		}
		r.anotar("passo: %s", resumo)
		if quebra == "" {
			quebra = q
		}
		return nil
	}
	for _, pagos := range rot.Agitado {
		if err := rodada(pagos, false); err != nil {
			return nil, err
		}
	}
	r.calma = true
	for i := range rot.Calmo {
		if err := rodada(0, i == rot.Calmo-1); err != nil {
			return nil, err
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
func Explorar(ctx context.Context, rot Roteiro, trabalhadores []Montar, falhas int, basta func(*Resultado) bool) (*Exploracao, error) {
	limpo, err := Executar(ctx, rot, trabalhadores[0], nil)
	if err != nil {
		return nil, err
	}
	if limpo.Quebra != "" {
		return nil, fmt.Errorf("quebra sem nenhuma falha: %s\n%s", limpo.Quebra, strings.Join(limpo.Eventos, "\n"))
	}
	x := &Exploracao{Execucoes: 1}
	vistos := map[string]bool{}
	nivel := []*Resultado{limpo}
	for range falhas {
		resultados, err := rodarNivel(ctx, rot, trabalhadores, expandir(nivel), basta)
		if err != nil {
			return nil, err
		}
		nivel = nil
		for _, r := range resultados {
			if r == nil {
				continue // a busca terminou antes deste plano
			}
			x.Execucoes++
			if r.Quebra == "" {
				nivel = append(nivel, r)
				continue
			}
			if tipo := tipoDe(r); !vistos[tipo] {
				vistos[tipo] = true
				x.Achados = append(x.Achados, r)
			}
			if basta != nil && basta(r) {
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

func rodarNivel(ctx context.Context, rot Roteiro, trabalhadores []Montar, planos []Plano, basta func(*Resultado) bool) ([]*Resultado, error) {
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
				r, err := Executar(ctx, rot, montar, planos[i])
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
