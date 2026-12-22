// Package hostil simula uma rede que reorganiza e um nó que mente, e procura a
// menor sequência de falhas que faz um sistema errar o crédito.
package hostil

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/arthurhrc/pacioli/internal/rede"
)

type Falha string

const (
	NoCaiu         Falha = "no-caiu"
	CabecaAntiga   Falha = "cabeca-antiga"
	BlocoNulo      Falha = "bloco-nulo"
	RamoAntigo     Falha = "ramo-antigo"
	Omite          Falha = "omite-evento"
	Repete         Falha = "repete-evento"
	FinalMentiroso Falha = "finalizado-mentiroso"
	ReorgApaga     Falha = "reorganiza-e-apaga"
	ReorgAdia      Falha = "reorganiza-e-adia"
	CaiAntes       Falha = "cai-antes-do-commit"
	CaiDepois      Falha = "cai-depois-do-commit"
)

var explicacao = map[Falha]string{
	NoCaiu:         "o nó não responde",
	CabecaAntiga:   "o nó responde com um último bloco atrasado",
	BlocoNulo:      "o nó diz que não conhece o bloco",
	RamoAntigo:     "o nó entrega o bloco do ramo abandonado",
	Omite:          "o nó esconde o evento de pagamento",
	Repete:         "o nó repete o evento de pagamento",
	FinalMentiroso: "o nó diz que o último bloco já é definitivo",
	ReorgApaga:     "a rede troca os dois últimos blocos e o pagamento some",
	ReorgAdia:      "a rede troca os dois últimos blocos e o pagamento volta em outro",
	CaiAntes:       "o processo cai antes do commit",
	CaiDepois:      "o processo cai logo depois do commit",
}

func (f Falha) Explicar() string { return explicacao[f] }

// ErrCaiu imita a morte do processo.
var ErrCaiu = errors.New("o processo caiu")

var errRede = errors.New("nó fora do ar")

const (
	valor = 100
	// A rede nunca troca blocos mais antigos que isto; o "finalized" honesto respeita.
	profundidadeFinal = 3
	profundidadeReorg = 2
)

var (
	Token   = rede.Endereco{0x70}
	Destino = rede.Endereco{0xde}
	cliente = rede.Endereco{0xc1}
)

type bloco struct {
	rede.Bloco
	recibos []rede.Recibo
	pagos   int
	ordens  []incluida
}

type Escolha struct {
	N     int
	Falha Falha
}

type Plano []Escolha

func (p Plano) String() string {
	partes := make([]string, len(p))
	for i, e := range p {
		partes[i] = fmt.Sprintf("%d:%s", e.N, e.Falha)
	}
	return strings.Join(partes, ",")
}

type Ponto struct {
	Onde   string
	Opcoes []Falha
}

// Rede implementa rede.No. Tudo nela é determinístico: o mesmo plano produz
// sempre os mesmos blocos e as mesmas mentiras.
type Rede struct {
	cadeia      []*bloco
	abandonados map[uint64]*bloco
	porHash     map[rede.Hash]*bloco
	ramo        byte

	// Do lado do envio: a fila por nonce, a taxa base e o que já foi assinado.
	fila      map[uint64]*ordem
	base      uint64
	assinadas map[rede.Hash]*ordem
	// SemTrava tira do Cofre a recusa de ids repetidos.
	SemTrava bool

	plano   Plano
	calma   bool
	usadas  int
	Pontos  []Ponto
	Eventos []string
}

func novaRede(plano Plano) *Rede {
	r := &Rede{
		plano: plano, calma: true, base: 100, abandonados: map[uint64]*bloco{}, porHash: map[rede.Hash]*bloco{},
		fila: map[uint64]*ordem{}, assinadas: map[rede.Hash]*ordem{},
	}
	r.minerar(0)
	return r
}

func (r *Rede) anotar(formato string, args ...any) {
	r.Eventos = append(r.Eventos, fmt.Sprintf(formato, args...))
}

// Minerar cria um bloco com tantos pagamentos ao destino. Serve ao preparo.
func (r *Rede) Minerar(pagos int) { r.minerar(pagos) }

func (r *Rede) minerar(pagos int) {
	b := &bloco{pagos: pagos}
	b.Numero = uint64(len(r.cadeia))
	if b.Numero > 0 {
		b.Pai = r.ponta().Hash
	}
	// Um recibo alheio em todo bloco, para o evento de interesse não estar sozinho.
	b.recibos = []rede.Recibo{{Sucesso: true, GasAcumulado: 21000, Bloom: make([]byte, 256)}}
	for range pagos {
		b.recibos = append(b.recibos, rede.Recibo{
			Tipo: 2, Sucesso: true, GasAcumulado: 73000, Bloom: make([]byte, 256),
			Logs: []rede.Log{rede.LogTransfer(Token, cliente, Destino, valor)},
		})
	}
	r.incluir(b)
	b.RaizRecibos = rede.RaizDosRecibos(b.recibos)
	b.Hash = rede.Keccak(binary.BigEndian.AppendUint64([]byte{r.ramo}, b.Numero), b.Pai[:], b.RaizRecibos[:])
	r.cadeia = append(r.cadeia, b)
	r.porHash[b.Hash] = b
}

func (r *Rede) ponta() *bloco { return r.cadeia[len(r.cadeia)-1] }

func (r *Rede) reorganizar(adia bool) {
	corte := max(1, len(r.cadeia)-profundidadeReorg)
	pagos := 0
	trocados := r.cadeia[corte:]
	for _, b := range trocados {
		pagos += b.pagos
		r.abandonados[b.Numero] = b
	}
	r.cadeia = slices.Clone(r.cadeia[:corte])
	r.ramo++
	// Enquanto os blocos novos nascem, a fila fica de lado: o que nela havia ou
	// voltou para ela só entra no último, se a troca for das que adiam.
	fila := r.fila
	r.fila = map[uint64]*ordem{}
	for i := range trocados {
		if i < len(trocados)-1 {
			r.minerar(0)
			continue
		}
		r.fila = fila
		if !adia {
			r.minerar(0)
			continue
		}
		for _, b := range trocados {
			for _, o := range b.ordens {
				if r.fila[o.tx.Nonce] == nil {
					r.fila[o.tx.Nonce] = o.ordem
				}
			}
		}
		r.minerar(pagos)
	}
}

// NaCadeia é a verdade: quanto o destino recebeu na cadeia atual.
func (r *Rede) NaCadeia() *big.Int {
	total := 0
	for _, b := range r.cadeia {
		total += b.pagos * valor
	}
	return big.NewInt(int64(total))
}

// ponto numera um contato com o mundo externo e aplica a falha do plano, se houver.
func (r *Rede) ponto(onde string, opcoes ...Falha) Falha {
	if r.calma {
		return ""
	}
	r.Pontos = append(r.Pontos, Ponto{onde, opcoes})
	for _, e := range r.plano {
		if e.N == len(r.Pontos) && slices.Contains(opcoes, e.Falha) {
			r.usadas++
			r.anotar("%s: %s", onde, e.Falha.Explicar())
			return e.Falha
		}
	}
	return ""
}

// consulta trata as falhas comuns a qualquer chamada ao nó.
func (r *Rede) consulta(onde string, opcoes ...Falha) (Falha, error) {
	opcoes = append(opcoes, NoCaiu)
	if len(r.cadeia) > 1 {
		opcoes = append(opcoes, ReorgApaga, ReorgAdia)
	}
	switch f := r.ponto(onde, opcoes...); f {
	case NoCaiu:
		return "", errRede
	case ReorgApaga, ReorgAdia:
		r.reorganizar(f == ReorgAdia)
		return "", nil
	default:
		return f, nil
	}
}

func (r *Rede) Bloco(_ context.Context, ref string) (*rede.Bloco, error) {
	switch ref {
	case rede.Ultimo:
		f, err := r.consulta("último bloco", CabecaAntiga)
		if err != nil {
			return nil, err
		}
		i := len(r.cadeia) - 1
		if f == CabecaAntiga {
			i = max(0, i-2)
		}
		return copiar(r.cadeia[i]), nil
	case rede.Finalizado:
		f, err := r.consulta("bloco definitivo", FinalMentiroso)
		if err != nil {
			return nil, err
		}
		if f == FinalMentiroso {
			return copiar(r.ponta()), nil
		}
		if len(r.cadeia) <= profundidadeFinal {
			return nil, nil
		}
		return copiar(r.cadeia[len(r.cadeia)-1-profundidadeFinal]), nil
	}
	var n uint64
	if _, err := fmt.Sscanf(ref, "0x%x", &n); err != nil {
		return nil, err
	}
	opcoes := []Falha{BlocoNulo}
	if r.abandonados[n] != nil {
		opcoes = append(opcoes, RamoAntigo)
	}
	f, err := r.consulta(fmt.Sprintf("bloco %d", n), opcoes...)
	if err != nil {
		return nil, err
	}
	if f == RamoAntigo {
		return copiar(r.abandonados[n]), nil
	}
	if f == BlocoNulo || n >= uint64(len(r.cadeia)) {
		return nil, nil
	}
	return copiar(r.cadeia[n]), nil
}

func copiar(b *bloco) *rede.Bloco { c := b.Bloco; return &c }

// Recibos responde até por blocos abandonados, como fazem os nós de verdade.
func (r *Rede) Recibos(_ context.Context, h rede.Hash) ([]rede.Recibo, error) {
	b := r.porHash[h]
	if b == nil {
		return nil, errRede
	}
	var opcoes []Falha
	if len(b.recibos) > 1 {
		opcoes = append(opcoes, Omite, Repete)
	}
	f, err := r.consulta(fmt.Sprintf("recibos do bloco %d", b.Numero), opcoes...)
	if err != nil {
		return nil, err
	}
	recibos := slices.Clone(b.recibos)
	switch f {
	case Omite:
		recibos = recibos[:1]
	case Repete:
		recibos = append(recibos, recibos[1])
	}
	return recibos, nil
}

// Commit é ligado a livro.Interromper.
func (r *Rede) Commit(momento string) error {
	f := CaiAntes
	if momento == "depois" {
		f = CaiDepois
	}
	if r.ponto("commit", f) == f {
		return ErrCaiu
	}
	return nil
}
