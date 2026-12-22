package rede_test

import (
	"errors"
	"testing"

	"github.com/arthurhrc/pacioli/internal/apoio"
	"github.com/arthurhrc/pacioli/internal/rede"
)

func TestRaizVazia(t *testing.T) {
	const vazia = "0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421"
	if r := rede.RaizDosRecibos(nil).String(); r != vazia {
		t.Fatal(r)
	}
}

// Um bloco com 200 transações passa por todos os formatos de nó da árvore e
// pelas chaves de um e dois bytes.
func TestProvaContraBlocosReais(t *testing.T) {
	a := apoio.NovoAnvil(t)
	para := rede.Endereco{1}
	a.Chamar(nil, "evm_setAutomine", false)
	for i := range 200 {
		tx := a.Transferencia(para, int64(i+1))
		if i == 0 {
			tx["gasPrice"] = "0x77359400" // formato antigo, sem tipo
		}
		a.Enviar(tx)
	}
	a.Minerar(1)

	b, err := a.Bloco(t.Context(), rede.Ultimo)
	if err != nil {
		t.Fatal(err)
	}
	recibos, err := a.Recibos(t.Context(), b.Hash)
	if err != nil {
		t.Fatal(err)
	}
	ts, err := rede.Transferencias(b, recibos, a.Token)
	if err != nil || len(ts) != 200 {
		t.Fatalf("%d transferências, %v", len(ts), err)
	}

	mentiras := map[string]func([]rede.Recibo) []rede.Recibo{
		"omite um recibo":  func(r []rede.Recibo) []rede.Recibo { return append(r[:70:70], r[71:]...) },
		"repete um recibo": func(r []rede.Recibo) []rede.Recibo { return append(r[:70:70], r[69:]...) },
		"omite um evento":  func(r []rede.Recibo) []rede.Recibo { r[70].Logs = nil; return r },
		"muda o valor": func(r []rede.Recibo) []rede.Recibo {
			l := r[70].Logs[0]
			l.Dados = append([]byte{1}, l.Dados[1:]...)
			r[70].Logs = []rede.Log{l}
			return r
		},
		"não entrega nada": func([]rede.Recibo) []rede.Recibo { return nil },
	}
	for nome, mentir := range mentiras {
		copia := append([]rede.Recibo(nil), recibos...)
		if _, err := rede.Transferencias(b, mentir(copia), a.Token); !errors.Is(err, rede.ErrProva) {
			t.Errorf("%s: passou pela prova, erro %v", nome, err)
		}
	}
}
