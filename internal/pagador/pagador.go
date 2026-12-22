// Package pagador envia as saídas de dinheiro que o livro reservou.
//
// Ele nunca conclui que pagou. Só envia, reenvia e aumenta a taxa; quem encerra
// um pagamento é o vigia, ao ver o evento do Cofre em um bloco provado.
package pagador

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/arthurhrc/pacioli/internal/livro"
	"github.com/arthurhrc/pacioli/internal/rede"
)

type Pagador struct {
	No           rede.NoDeEnvio
	Livro        *livro.Livro
	Chave        rede.Assinador
	Cofre, Token rede.Endereco
	Cadeia       uint64
	// Paciencia é quanto esperar antes de trocar uma transação por outra mais cara.
	Paciencia time.Duration
	// TaxaTeto limita o preço por gás. Acima dela o pagamento espera.
	TaxaTeto uint64
	Agora    func() time.Time

	// Defeitos plantados pelos testes.
	semSubstituir, semRenumerar bool
}

// Passo cuida de cada pagamento que a rede ainda não mostrou. Um que falha não
// segura os outros.
func (p *Pagador) Passo(ctx context.Context) error {
	abertos, emUso, err := p.Livro.Abertos(ctx)
	if err != nil || len(abertos) == 0 {
		return err
	}
	usado, err := p.No.Nonce(ctx, p.Chave.Endereco(), rede.Ultimo)
	if err != nil {
		return err
	}
	usadoDeVez, err := p.No.Nonce(ctx, p.Chave.Endereco(), rede.Finalizado)
	if err != nil {
		return err
	}
	var erros []error
	for _, a := range abertos {
		if err := p.cuidar(ctx, a, emUso, usado, min(usado, usadoDeVez)); err != nil {
			erros = append(erros, fmt.Errorf("pagamento %s: %w", a.ID, err))
		}
	}
	return errors.Join(erros...)
}

func (p *Pagador) cuidar(ctx context.Context, a livro.Aberto, emUso map[uint64]bool, usado, usadoDeVez uint64) error {
	if p.precisaDeNonce(a, emUso, usado, usadoDeVez) {
		n, err := p.Livro.Numerar(ctx, a.ID, usado)
		if err != nil {
			return err
		}
		emUso[n] = true
		a.Nonce, a.Ultima = &n, nil
	}
	t := a.Ultima
	if t == nil || t.Cancela != a.Cancela || p.Agora().Sub(t.CriadaEm) >= p.Paciencia && !p.semSubstituir {
		nova, err := p.montar(ctx, a)
		if err != nil && t == nil {
			return err
		}
		if err == nil && nova != nil {
			// Gravada antes de enviada: depois de uma queda, a mesma transação é reenviada.
			if err := p.Livro.Tentar(ctx, a.ID, *a.Nonce, *nova); err != nil {
				return err
			}
			t = nova
		}
	}
	// Reenviar a mesma transação não tem efeito se o nó já a conhece.
	return p.No.Enviar(ctx, t.Crua)
}

// precisaDeNonce decide se o pagamento deve trocar de nonce. A resposta pode se
// apoiar em um nó que mente, e tudo bem: se as duas transações entrarem na rede,
// o Cofre recusa a segunda.
func (p *Pagador) precisaDeNonce(a livro.Aberto, emUso map[uint64]bool, usado, usadoDeVez uint64) bool {
	if a.Nonce == nil {
		return true
	}
	if p.semRenumerar {
		return false
	}
	// O nonce foi gasto de vez e o pagamento não apareceu: a transação falhou.
	if *a.Nonce < usadoDeVez {
		return true
	}
	// Ninguém vai usar o próximo nonce da conta, então este nunca chegaria a vez.
	return *a.Nonce > usado && usado == usadoDeVez && !emUso[usado]
}

// montar assina uma transação nova, ou devolve nil se a taxa já está no teto.
func (p *Pagador) montar(ctx context.Context, a livro.Aberto) (*livro.Tentativa, error) {
	id := livro.ChaveDoPagamento(a.ID)
	dados := rede.DadosDePagar(id, p.Token, a.Destino, a.Valor)
	if a.Cancela {
		dados = rede.DadosDeCancelar(id)
	}
	base, gorjeta, err := p.No.Taxas(ctx)
	if err != nil {
		return nil, err
	}
	if base > (math.MaxInt64-gorjeta)/2 {
		return nil, fmt.Errorf("taxa base absurda: %d", base)
	}
	// O dobro da taxa base aguenta seis blocos cheios seguidos.
	taxa := min(2*base+gorjeta, p.TaxaTeto)
	u := a.Ultima
	if u != nil {
		// Os nós só aceitam a troca com pelo menos 10% a mais nos dois campos.
		gorjeta = max(gorjeta, u.Gorjeta+u.Gorjeta/8+1)
		taxa = max(taxa, u.TaxaMaxima+u.TaxaMaxima/8+1)
		if taxa > p.TaxaTeto {
			return nil, nil
		}
	}
	gas, err := p.No.Estimar(ctx, p.Chave.Endereco(), p.Cofre, dados)
	if err != nil {
		if u == nil || u.Cancela != a.Cancela {
			return nil, err // sem estimativa não há por que gastar gás
		}
		gas = u.Gas
	} else {
		gas += gas / 3
	}
	crua, hash, err := p.Chave.Assinar(rede.Tx{
		Cadeia: p.Cadeia, Nonce: *a.Nonce, Gas: gas, Gorjeta: min(gorjeta, taxa), TaxaMaxima: taxa, Para: p.Cofre, Dados: dados,
	})
	if err != nil {
		return nil, err
	}
	return &livro.Tentativa{
		Hash: hash, Cancela: a.Cancela, Gas: gas, Gorjeta: min(gorjeta, taxa), TaxaMaxima: taxa, Crua: crua, CriadaEm: p.Agora(),
	}, nil
}
