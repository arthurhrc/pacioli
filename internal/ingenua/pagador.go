package ingenua

import (
	"context"

	"github.com/arthurhrc/pacioli/internal/rede"
)

// Pagador é o laço que todo mundo escreve primeiro: pega o próximo nonce,
// envia e, se deu erro, tenta de novo.
type Pagador struct {
	No     rede.NoDeEnvio
	Conta  rede.Endereco
	Montar func(nonce uint64) (crua []byte)
	Pago   bool
}

func (p *Pagador) Passo(ctx context.Context) error {
	if p.Pago {
		return nil
	}
	nonce, err := p.No.Nonce(ctx, p.Conta, rede.Ultimo)
	if err != nil {
		return err
	}
	if err := p.No.Enviar(ctx, p.Montar(nonce)); err != nil {
		return err
	}
	p.Pago = true
	return nil
}
