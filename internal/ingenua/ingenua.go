// Package ingenua é a loja que o Pacioli existe para substituir: lê os blocos
// novos, credita na hora e nunca olha para trás.
package ingenua

import (
	"context"
	"math/big"

	"github.com/arthurhrc/pacioli/internal/rede"
)

type Loja struct {
	No        rede.No
	Token     rede.Endereco
	Recebe    rede.Endereco
	Proximo   uint64
	creditado big.Int
}

func (l *Loja) Passo(ctx context.Context) error {
	cabeca, err := l.No.Bloco(ctx, rede.Ultimo)
	if err != nil || cabeca == nil {
		return err
	}
	for ; l.Proximo <= cabeca.Numero; l.Proximo++ {
		b, err := l.No.Bloco(ctx, rede.Numero(l.Proximo))
		if err != nil || b == nil {
			return err
		}
		recibos, err := l.No.Recibos(ctx, b.Hash)
		if err != nil {
			return err
		}
		for _, t := range rede.Extrair(recibos, l.Token) {
			if t.Para == l.Recebe {
				l.creditado.Add(&l.creditado, t.Valor)
			}
		}
	}
	return nil
}

func (l *Loja) Creditado(context.Context) (*big.Int, error) { return &l.creditado, nil }
