// Package vigia acompanha a cadeia e mantém o livro igual a ela.
package vigia

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/arthurhrc/pacioli/internal/livro"
	"github.com/arthurhrc/pacioli/internal/rede"
)

// ErrNo indica uma resposta que não combina com as anteriores. É esperado
// durante uma reorganização ou com nós atrás de um balanceador; o próximo
// passo recomeça da ponta.
var ErrNo = errors.New("o nó respondeu de forma inconsistente")

type Vigia struct {
	No    rede.No
	Livro *livro.Livro
	Token rede.Endereco
	// Cofre é de onde saem os pagamentos. Zero desliga essa parte.
	Cofre rede.Endereco
	// Inicio é o primeiro bloco a ler quando o livro está vazio.
	Inicio uint64
	// MinConfirmacoes vale junto com o "finalized" do nó: os dois precisam concordar.
	MinConfirmacoes uint64

	// Defeitos plantados pelos testes, para provar que a exploração os encontra.
	semProva, semMinimo bool
}

func inconsistente(formato string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrNo, fmt.Sprintf(formato, args...))
}

func (v *Vigia) bloco(ctx context.Context, n uint64) (*rede.Bloco, error) {
	b, err := v.No.Bloco(ctx, rede.Numero(n))
	if err != nil {
		return nil, err
	}
	if b == nil || b.Numero != n {
		return nil, inconsistente("não entregou o bloco %d", n)
	}
	return b, nil
}

// Passo leva o livro até a ponta atual da rede. Um erro no meio não estraga
// nada: cada bloco é gravado inteiro ou não é gravado.
func (v *Vigia) Passo(ctx context.Context) error {
	ponta, err := v.Livro.Ponta(ctx)
	if err != nil {
		return err
	}
	cabeca, err := v.No.Bloco(ctx, rede.Ultimo)
	if err != nil {
		return err
	}
	if cabeca == nil {
		return inconsistente("não informou o último bloco")
	}
	if ponta != nil {
		if ponta, err = v.alinhar(ctx, ponta, cabeca.Numero); err != nil {
			return err
		}
	}
	proximo := v.Inicio
	if ponta != nil {
		proximo = ponta.Numero + 1
	}
	for ; proximo <= cabeca.Numero; proximo++ {
		if ponta, err = v.avancar(ctx, ponta, proximo); err != nil {
			return err
		}
	}
	if ponta == nil {
		return nil
	}
	return v.finalizar(ctx, ponta)
}

// alinhar compara hashes para trás até achar um bloco em comum e estorna o que
// ficou fora da cadeia. Comparar só o número não revela uma reorganização.
func (v *Vigia) alinhar(ctx context.Context, ponta *livro.Ponta, cabeca uint64) (*livro.Ponta, error) {
	inicio := min(ponta.Numero, cabeca)
	for n := inicio; ; n-- {
		nosso, err := v.Livro.Bloco(ctx, n)
		if err != nil {
			return nil, err
		}
		if nosso == nil {
			if cabeca < ponta.Numero && n == inicio {
				return nil, inconsistente("está antes do início do livro")
			}
			return nil, fmt.Errorf("%w: nenhum bloco em comum com o livro", livro.ErrFinalidade)
		}
		dele, err := v.bloco(ctx, n)
		if err != nil {
			return nil, err
		}
		if dele.Hash == nosso.Hash {
			if n == inicio {
				return ponta, nil // nada mudou, ou o nó só está atrasado
			}
			return nosso, v.Livro.Desfazer(ctx, ponta, nosso)
		}
		if n == 0 {
			return nil, fmt.Errorf("%w: até o bloco zero é outro", livro.ErrFinalidade)
		}
	}
}

func (v *Vigia) avancar(ctx context.Context, ponta *livro.Ponta, n uint64) (*livro.Ponta, error) {
	b, err := v.bloco(ctx, n)
	if err != nil {
		return nil, err
	}
	if ponta != nil && b.Pai != ponta.Hash {
		return nil, inconsistente("o bloco %d não continua a cadeia", n)
	}
	recibos, err := v.No.Recibos(ctx, b.Hash)
	if err != nil {
		return nil, err
	}
	saidas := rede.ExtrairSaidas(recibos, v.Cofre)
	ts, err := rede.Transferencias(b, recibos, v.Token)
	if v.semProva {
		ts, err = rede.Extrair(recibos, v.Token), nil
	}
	if err != nil {
		return nil, err
	}
	if err := v.Livro.Aplicar(ctx, ponta, b, v.Token, ts, saidas); err != nil {
		return nil, err
	}
	return &livro.Ponta{Numero: b.Numero, Hash: b.Hash}, nil
}

func (v *Vigia) finalizar(ctx context.Context, ponta *livro.Ponta) error {
	f, err := v.No.Bloco(ctx, rede.Finalizado)
	if err != nil || f == nil {
		return err
	}
	if f.Numero > ponta.Numero {
		return nil // o nó já sabe mais que o livro; o próximo passo alcança
	}
	nosso, err := v.Livro.Bloco(ctx, f.Numero)
	if err != nil || nosso == nil {
		return err
	}
	if nosso.Hash != f.Hash {
		return inconsistente("o bloco definitivo %d não é o nosso", f.Numero)
	}
	limite := f.Numero
	if !v.semMinimo {
		if ponta.Numero < v.MinConfirmacoes {
			return nil
		}
		limite = min(limite, ponta.Numero-v.MinConfirmacoes)
	}
	return v.Livro.Finalizar(ctx, ponta, limite)
}

// Seguir repete Passo, e depois dele as outras tarefas, até o contexto acabar.
// Só para sozinho se a rede desfizer algo definitivo ou mostrar uma saída
// desconhecida, porque aí uma pessoa precisa decidir.
func (v *Vigia) Seguir(ctx context.Context, intervalo time.Duration, tarefas ...func(context.Context) error) error {
	t := time.NewTicker(intervalo)
	defer t.Stop()
	for {
		err := v.Passo(ctx)
		for _, t := range tarefas {
			if err == nil {
				err = t(ctx)
			}
		}
		switch {
		case ctx.Err() != nil:
			return nil
		case errors.Is(err, livro.ErrFinalidade), errors.Is(err, livro.ErrSaidaEstranha):
			return err
		case err != nil:
			slog.Warn("passo não concluído, tentando de novo", "erro", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}
