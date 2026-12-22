package rede

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/big"

	"github.com/decred/dcrd/dcrec/secp256k1/v4"
	"github.com/decred/dcrd/dcrec/secp256k1/v4/ecdsa"
)

// NoDeEnvio é o que a saída de dinheiro pergunta e pede a um nó. Nenhuma
// resposta daqui encerra um pagamento; isso só vem de um evento provado.
type NoDeEnvio interface {
	// Nonce é a quantidade de transações da conta até o bloco dado.
	Nonce(ctx context.Context, conta Endereco, ref string) (uint64, error)
	// Taxas devolve a taxa base atual e uma gorjeta razoável, em wei por gás.
	Taxas(ctx context.Context) (base, gorjeta uint64, err error)
	Estimar(ctx context.Context, de, para Endereco, dados []byte) (gas uint64, err error)
	Enviar(ctx context.Context, crua []byte) error
}

// Tx é uma transação EIP-1559 sem valor em moeda da rede.
type Tx struct {
	Cadeia, Nonce, Gas  uint64
	Gorjeta, TaxaMaxima uint64
	Para                Endereco
	Dados               []byte
}

func (t Tx) campos() [][]byte {
	return [][]byte{
		rlpNumero(t.Cadeia), rlpNumero(t.Nonce), rlpNumero(t.Gorjeta), rlpNumero(t.TaxaMaxima), rlpNumero(t.Gas),
		rlpBytes(t.Para[:]), rlpNumero(0), rlpBytes(t.Dados), rlpLista(),
	}
}

type Assinador interface {
	Endereco() Endereco
	// Assinar devolve a transação pronta para envio e o hash dela.
	Assinar(Tx) (crua []byte, hash Hash, err error)
}

// Chave assina em memória. Serve para rede de testes; dinheiro de verdade pede
// um cofre de chaves atrás da mesma interface.
type Chave struct{ privada *secp256k1.PrivateKey }

func LerChave(texto string) (*Chave, error) {
	var b Hash
	if err := b.UnmarshalText([]byte(texto)); err != nil {
		return nil, errors.New("chave: esperado 0x e 32 bytes")
	}
	var n secp256k1.ModNScalar
	if n.SetByteSlice(b[:]) || n.IsZero() {
		return nil, errors.New("chave: fora do intervalo da curva")
	}
	return &Chave{secp256k1.NewPrivateKey(&n)}, nil
}

func (c *Chave) Endereco() (e Endereco) {
	h := Keccak(c.privada.PubKey().SerializeUncompressed()[1:])
	copy(e[:], h[12:])
	return
}

func (c *Chave) Assinar(t Tx) ([]byte, Hash, error) {
	campos := t.campos()
	resumo := Keccak([]byte{2}, rlpLista(campos...))
	// O primeiro byte é 27 mais a paridade; depois vêm r e s. s já sai na metade baixa.
	a := ecdsa.SignCompact(c.privada, resumo[:], false)
	paridade := uint64(a[0] - 27)
	if paridade > 1 {
		return nil, Hash{}, errors.New("assinatura fora do formato da rede")
	}
	campos = append(campos, rlpNumero(paridade), rlpInteiro(a[1:33]), rlpInteiro(a[33:]))
	crua := append([]byte{2}, rlpLista(campos...)...)
	return crua, Keccak(crua), nil
}

func rlpInteiro(b []byte) []byte { return rlpBytes(new(big.Int).SetBytes(b).Bytes()) }

var (
	seletorPagar     = seletor("pagar(bytes32,address,address,uint256)")
	seletorCancelar  = seletor("cancelar(bytes32)")
	assinaturaPago   = Keccak([]byte("Pago(bytes32,address,address,uint256)"))
	assinaturaCancel = Keccak([]byte("Cancelado(bytes32)"))
)

func seletor(funcao string) []byte { h := Keccak([]byte(funcao)); return h[:4] }

func palavra(b []byte) (h Hash) { copy(h[32-len(b):], b); return }

func montar(seletor []byte, palavras ...Hash) []byte {
	d := append([]byte(nil), seletor...)
	for _, p := range palavras {
		d = append(d, p[:]...)
	}
	return d
}

func DadosDePagar(id Hash, token, para Endereco, valor *big.Int) []byte {
	return montar(seletorPagar, id, palavra(token[:]), palavra(para[:]), palavra(valor.Bytes()))
}

func DadosDeCancelar(id Hash) []byte { return montar(seletorCancelar, id) }

// LerChamadaAoCofre desfaz DadosDePagar e DadosDeCancelar. O valor é nil em um
// cancelamento. Usado pela rede simulada.
func LerChamadaAoCofre(dados []byte) (id Hash, para Endereco, valor *big.Int, ok bool) {
	switch {
	case len(dados) == 4+4*32 && bytes.Equal(dados[:4], seletorPagar):
		copy(para[:], dados[4+64+12:])
		valor = new(big.Int).SetBytes(dados[4+96:])
	case len(dados) == 4+32 && bytes.Equal(dados[:4], seletorCancelar):
	default:
		return
	}
	copy(id[:], dados[4:])
	return id, para, valor, true
}

// Saida é um evento do Cofre que encerra um pagamento.
type Saida struct {
	ID          Hash
	Cancelada   bool
	Token, Para Endereco
	Valor       *big.Int
}

// ExtrairSaidas lê os eventos do Cofre. Os recibos já devem ter sido conferidos.
func ExtrairSaidas(recibos []Recibo, cofre Endereco) []Saida {
	var ss []Saida
	for _, r := range recibos {
		for _, l := range r.Logs {
			if l.Contrato != cofre || len(l.Topicos) == 0 {
				continue
			}
			switch {
			case l.Topicos[0] == assinaturaPago && len(l.Topicos) == 4 && len(l.Dados) == 32:
				s := Saida{ID: l.Topicos[1], Valor: new(big.Int).SetBytes(l.Dados)}
				copy(s.Token[:], l.Topicos[2][12:])
				copy(s.Para[:], l.Topicos[3][12:])
				ss = append(ss, s)
			case l.Topicos[0] == assinaturaCancel && len(l.Topicos) == 2:
				ss = append(ss, Saida{ID: l.Topicos[1], Cancelada: true})
			}
		}
	}
	return ss
}

// LogDeSaida monta o evento que o Cofre emite. Usado pela rede simulada.
func LogDeSaida(cofre Endereco, s Saida) Log {
	if s.Cancelada {
		return Log{Contrato: cofre, Topicos: []Hash{assinaturaCancel, s.ID}}
	}
	v := palavra(s.Valor.Bytes())
	return Log{Contrato: cofre, Topicos: []Hash{assinaturaPago, s.ID, palavra(s.Token[:]), palavra(s.Para[:])}, Dados: v[:]}
}

func (r *RPC) numero(ctx context.Context, metodo string, params ...any) (uint64, error) {
	var q quantidade
	err := r.Chamar(ctx, &q, metodo, params...)
	return uint64(q), err
}

func (r *RPC) Nonce(ctx context.Context, conta Endereco, ref string) (uint64, error) {
	return r.numero(ctx, "eth_getTransactionCount", conta.String(), ref)
}

func (r *RPC) Taxas(ctx context.Context) (base, gorjeta uint64, err error) {
	var b *struct{ BaseFeePerGas *quantidade }
	if err = r.Chamar(ctx, &b, "eth_getBlockByNumber", Ultimo, false); err != nil {
		return
	}
	if b == nil || b.BaseFeePerGas == nil {
		return 0, 0, errors.New("a rede não informa taxa base")
	}
	gorjeta, err = r.numero(ctx, "eth_maxPriorityFeePerGas")
	return uint64(*b.BaseFeePerGas), gorjeta, err
}

func (r *RPC) Estimar(ctx context.Context, de, para Endereco, dados []byte) (uint64, error) {
	return r.numero(ctx, "eth_estimateGas", map[string]string{"from": de.String(), "to": para.String(), "data": fmt.Sprintf("0x%x", dados)})
}

func (r *RPC) Enviar(ctx context.Context, crua []byte) error {
	return r.Chamar(ctx, nil, "eth_sendRawTransaction", fmt.Sprintf("0x%x", crua))
}

func (r *RPC) Cadeia(ctx context.Context) (uint64, error) { return r.numero(ctx, "eth_chainId") }
