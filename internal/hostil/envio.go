package hostil

import (
	"context"
	"errors"
	"fmt"
	"math/big"

	"github.com/arthurhrc/pacioli/internal/rede"
)

const (
	RespostaPerdida Falha = "resposta-perdida"
	Esquece         Falha = "no-esquece-a-transacao"
	NonceAtrasado   Falha = "nonce-atrasado"
	NonceAdiantado  Falha = "nonce-adiantado"
	EstimaPouco     Falha = "gas-subestimado"
	TaxaSobe        Falha = "taxa-sobe"
)

func init() {
	explicacao[RespostaPerdida] = "o nó aceita a transação, mas a resposta se perde"
	explicacao[Esquece] = "o nó diz que aceitou e descarta a transação"
	explicacao[NonceAtrasado] = "o nó informa um nonce menor que o real"
	explicacao[NonceAdiantado] = "o nó informa um nonce maior que o real"
	explicacao[EstimaPouco] = "o nó estima menos gás que o necessário"
	explicacao[TaxaSobe] = "a taxa da rede triplica"
}

const gasNecessario = 60_000

var (
	Cofre    = rede.Endereco{0xc0}
	Operador = rede.Endereco{0x09}
	Ana      = rede.Endereco{0xa4}
)

// ordem é o efeito de uma transação da nossa conta, já decodificado.
type ordem struct {
	tx    rede.Tx
	hash  rede.Hash
	saida *rede.Saida // nil em uma transferência direta, sem passar pelo Cofre
	para  rede.Endereco
	valor int64
}

// Assinador assina de mentira e deixa a rede simulada entender a transação.
type Assinador struct{ R *Rede }

func (a Assinador) Endereco() rede.Endereco { return Operador }

func (a Assinador) Assinar(t rede.Tx) ([]byte, rede.Hash, error) {
	h := rede.Keccak([]byte(fmt.Sprintf("%+v", t)))
	o := &ordem{tx: t, hash: h}
	id, para, v, ok := rede.LerChamadaAoCofre(t.Dados)
	if !ok {
		return nil, h, errors.New("chamada desconhecida")
	}
	o.saida = &rede.Saida{ID: id, Cancelada: v == nil, Token: Token, Para: para, Valor: v}
	if v != nil {
		o.para, o.valor = para, v.Int64()
	}
	a.R.assinadas[h] = o
	return h[:], h, nil
}

// TransferenciaDireta é como a versão ingênua paga: sem id e sem Cofre.
func (r *Rede) TransferenciaDireta(nonce uint64, para rede.Endereco, valor int64) []byte {
	t := rede.Tx{Nonce: nonce, Gas: gasNecessario, TaxaMaxima: 1 << 40, Gorjeta: 1, Para: Token}
	h := rede.Keccak([]byte{byte(nonce), byte(valor)}, para[:])
	r.assinadas[h] = &ordem{tx: t, hash: h, para: para, valor: valor}
	return h[:]
}

// conta refaz o estado da nossa conta e do Cofre a partir da cadeia.
func (r *Rede) conta(ate int) (nonce uint64, encerrados map[rede.Hash]bool) {
	encerrados = map[rede.Hash]bool{}
	for _, b := range r.cadeia[:ate+1] {
		for _, i := range b.ordens {
			nonce++
			if i.valeu && i.saida != nil {
				encerrados[i.saida.ID] = true
			}
		}
	}
	return
}

// Pago é a verdade sobre a saída: quanto a Ana recebeu na cadeia atual.
func (r *Rede) Pago() *big.Int {
	var total int64
	for _, b := range r.cadeia {
		for _, i := range b.ordens {
			if i.valeu && i.para == Ana {
				total += i.valor
			}
		}
	}
	return big.NewInt(total)
}

type incluida struct {
	*ordem
	valeu bool
}

// incluir põe no bloco novo o que está na fila, em ordem de nonce.
func (r *Rede) incluir(b *bloco) {
	nonce, encerrados := uint64(0), map[rede.Hash]bool{}
	if len(r.cadeia) > 0 {
		nonce, encerrados = r.conta(len(r.cadeia) - 1)
	}
	for {
		o := r.fila[nonce]
		if o == nil || o.tx.TaxaMaxima < r.base {
			return
		}
		delete(r.fila, nonce)
		nonce++
		valeu := o.tx.Gas >= gasNecessario
		if o.saida != nil && !r.SemTrava {
			valeu = valeu && !encerrados[o.saida.ID]
		}
		recibo := rede.Recibo{Tipo: 2, Sucesso: valeu, GasAcumulado: 21000 * uint64(len(b.recibos)+1), Bloom: make([]byte, 256), Tx: o.hash}
		if valeu {
			recibo.Logs = []rede.Log{rede.LogTransfer(Token, Cofre, o.para, o.valor)}
			if o.saida != nil {
				encerrados[o.saida.ID] = true
				recibo.Logs = append(recibo.Logs, rede.LogDeSaida(Cofre, *o.saida))
			}
		}
		b.recibos = append(b.recibos, recibo)
		b.ordens = append(b.ordens, incluida{o, valeu})
	}
}

func (r *Rede) Nonce(_ context.Context, _ rede.Endereco, ref string) (uint64, error) {
	f, err := r.consulta("nonce ("+ref+")", NonceAtrasado, NonceAdiantado)
	if err != nil {
		return 0, err
	}
	ate := len(r.cadeia) - 1
	if ref == rede.Finalizado {
		ate = max(0, ate-profundidadeFinal)
	}
	n, _ := r.conta(ate)
	switch f {
	case NonceAtrasado:
		n -= min(n, 1)
	case NonceAdiantado:
		n += 2
	}
	return n, nil
}

func (r *Rede) Taxas(context.Context) (base, gorjeta uint64, err error) {
	f, err := r.consulta("taxas", TaxaSobe)
	if err != nil {
		return 0, 0, err
	}
	base = r.base
	if f == TaxaSobe {
		r.base *= 3 // sobe logo depois da resposta, com a transação a caminho
	}
	return base, 10, nil
}

func (r *Rede) Estimar(_ context.Context, _, _ rede.Endereco, dados []byte) (uint64, error) {
	f, err := r.consulta("estimativa de gás", EstimaPouco)
	if err != nil {
		return 0, err
	}
	id, _, _, _ := rede.LerChamadaAoCofre(dados)
	if _, encerrados := r.conta(len(r.cadeia) - 1); encerrados[id] && !r.SemTrava {
		return 0, errors.New("execution reverted: JaEncerrado")
	}
	if f == EstimaPouco {
		return gasNecessario / 3, nil
	}
	return gasNecessario, nil
}

func (r *Rede) Enviar(_ context.Context, crua []byte) error {
	f, err := r.consulta("envio", RespostaPerdida, Esquece, TaxaSobe)
	if err != nil {
		return err
	}
	if f == TaxaSobe {
		r.base *= 3
	}
	if f == Esquece {
		return nil
	}
	var h rede.Hash
	copy(h[:], crua)
	o := r.assinadas[h]
	if o == nil {
		return errors.New("transação ilegível")
	}
	nonce, _ := r.conta(len(r.cadeia) - 1)
	atual := r.fila[o.tx.Nonce]
	switch {
	case o.tx.Nonce < nonce:
		return errors.New("nonce too low")
	case atual != nil && atual.hash == o.hash:
		return errors.New("already known")
	case atual != nil && (o.tx.TaxaMaxima < atual.tx.TaxaMaxima*11/10 || o.tx.Gorjeta < atual.tx.Gorjeta*11/10):
		return errors.New("replacement transaction underpriced")
	}
	r.fila[o.tx.Nonce] = o
	if f == RespostaPerdida {
		return errRede
	}
	return nil
}
