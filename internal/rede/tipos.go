// Package rede fala com um nó Ethereum e confere o que ele responde.
package rede

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"golang.org/x/crypto/sha3"
)

type Hash [32]byte
type Endereco [20]byte

func Keccak(partes ...[]byte) (h Hash) {
	k := sha3.NewLegacyKeccak256()
	for _, p := range partes {
		k.Write(p)
	}
	k.Sum(h[:0])
	return
}

func (h Hash) String() string     { return "0x" + hex.EncodeToString(h[:]) }
func (e Endereco) String() string { return "0x" + hex.EncodeToString(e[:]) }

func (h *Hash) UnmarshalText(t []byte) error     { return lerFixo(h[:], string(t)) }
func (e *Endereco) UnmarshalText(t []byte) error { return lerFixo(e[:], string(t)) }

func lerFixo(destino []byte, s string) error {
	b, err := lerHex(s)
	if err != nil || len(b) != len(destino) {
		return fmt.Errorf("esperado 0x e %d bytes, recebido %q", len(destino), s)
	}
	copy(destino, b)
	return nil
}

func lerHex(s string) ([]byte, error) {
	resto, ok := strings.CutPrefix(s, "0x")
	if !ok {
		return nil, fmt.Errorf("falta 0x em %q", s)
	}
	return hex.DecodeString(resto)
}

// Bloco traz só o que o Pacioli usa do cabeçalho.
type Bloco struct {
	Numero      uint64
	Hash, Pai   Hash
	RaizRecibos Hash
}

type Log struct {
	Contrato Endereco
	Topicos  []Hash
	Dados    []byte
}

type Recibo struct {
	Tipo         byte
	Sucesso      bool
	GasAcumulado uint64
	Bloom        []byte
	Logs         []Log
	// Tx não faz parte da prova: é informação do nó, só para consulta.
	Tx Hash
}

// Transferencia é um evento Transfer do token, já conferido.
type Transferencia struct {
	Para  Endereco
	Valor *big.Int
	Tx    Hash
	// Indice é a posição do evento no bloco, contada por nós.
	Indice int
}

const (
	Ultimo     = "latest"
	Finalizado = "finalized"
)

// No é a fonte de blocos. Ela pode mentir; quem usa precisa conferir.
type No interface {
	// Bloco devolve nil sem erro quando o nó não conhece o bloco.
	Bloco(ctx context.Context, ref string) (*Bloco, error)
	Recibos(ctx context.Context, bloco Hash) ([]Recibo, error)
}

func Numero(n uint64) string { return fmt.Sprintf("0x%x", n) }

// ErrProva indica recibos que não correspondem ao cabeçalho do bloco.
var ErrProva = errors.New("os recibos não batem com o cabeçalho do bloco")

var assinaturaTransfer = Keccak([]byte("Transfer(address,address,uint256)"))

// Transferencias confere os recibos contra o cabeçalho e extrai os eventos do token.
func Transferencias(b *Bloco, recibos []Recibo, token Endereco) ([]Transferencia, error) {
	if RaizDosRecibos(recibos) != b.RaizRecibos {
		return nil, fmt.Errorf("bloco %d: %w", b.Numero, ErrProva)
	}
	return Extrair(recibos, token), nil
}

// Extrair lê os eventos sem conferir nada.
func Extrair(recibos []Recibo, token Endereco) []Transferencia {
	var ts []Transferencia
	i := -1
	for _, r := range recibos {
		for _, l := range r.Logs {
			i++
			if l.Contrato != token || len(l.Topicos) != 3 || l.Topicos[0] != assinaturaTransfer || len(l.Dados) != 32 {
				continue
			}
			t := Transferencia{Valor: new(big.Int).SetBytes(l.Dados), Tx: r.Tx, Indice: i}
			copy(t.Para[:], l.Topicos[2][12:])
			ts = append(ts, t)
		}
	}
	return ts
}

// LogTransfer monta o evento que um token emite. Usado pela rede simulada.
func LogTransfer(token, de, para Endereco, valor int64) Log {
	var tDe, tPara, v Hash
	copy(tDe[12:], de[:])
	copy(tPara[12:], para[:])
	big.NewInt(valor).FillBytes(v[:])
	return Log{Contrato: token, Topicos: []Hash{assinaturaTransfer, tDe, tPara}, Dados: v[:]}
}
