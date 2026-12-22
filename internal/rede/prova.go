package rede

import (
	"bytes"
	"encoding/binary"
	"sort"
)

// A raiz dos recibos é uma árvore de Merkle-Patricia cujas chaves são as
// posições das transações. Refazê-la prova que nenhum evento foi omitido,
// repetido ou alterado em relação ao cabeçalho.

func rlpBytes(b []byte) []byte {
	if len(b) == 1 && b[0] < 0x80 {
		return b
	}
	return append(rlpTamanho(0x80, len(b)), b...)
}

func rlpLista(itens ...[]byte) []byte {
	corpo := bytes.Join(itens, nil)
	return append(rlpTamanho(0xc0, len(corpo)), corpo...)
}

func rlpTamanho(base byte, n int) []byte {
	if n < 56 {
		return []byte{base + byte(n)}
	}
	t := semZeros(uint64(n))
	return append([]byte{base + 55 + byte(len(t))}, t...)
}

func rlpNumero(n uint64) []byte { return rlpBytes(semZeros(n)) }

func semZeros(n uint64) []byte {
	return bytes.TrimLeft(binary.BigEndian.AppendUint64(nil, n), "\x00")
}

func (r Recibo) codificar() []byte {
	sucesso := uint64(0)
	if r.Sucesso {
		sucesso = 1
	}
	logs := make([][]byte, len(r.Logs))
	for i, l := range r.Logs {
		topicos := make([][]byte, len(l.Topicos))
		for j, t := range l.Topicos {
			topicos[j] = rlpBytes(t[:])
		}
		logs[i] = rlpLista(rlpBytes(l.Contrato[:]), rlpLista(topicos...), rlpBytes(l.Dados))
	}
	corpo := rlpLista(rlpNumero(sucesso), rlpNumero(r.GasAcumulado), rlpBytes(r.Bloom), rlpLista(logs...))
	if r.Tipo == 0 {
		return corpo
	}
	return append([]byte{r.Tipo}, corpo...)
}

type folha struct{ chave, valor []byte }

// RaizDosRecibos calcula o receiptsRoot de um bloco.
func RaizDosRecibos(recibos []Recibo) Hash {
	folhas := make([]folha, len(recibos))
	for i, r := range recibos {
		var meios []byte
		for _, b := range rlpNumero(uint64(i)) {
			meios = append(meios, b>>4, b&15)
		}
		folhas[i] = folha{meios, r.codificar()}
	}
	sort.Slice(folhas, func(i, j int) bool { return bytes.Compare(folhas[i].chave, folhas[j].chave) < 0 })
	return Keccak(noDaArvore(folhas))
}

// noDaArvore codifica a subárvore das folhas, que vêm ordenadas. As chaves são
// RLP de números, e por isso nenhuma é prefixo de outra.
func noDaArvore(fs []folha) []byte {
	switch len(fs) {
	case 0:
		return []byte{0x80}
	case 1:
		return rlpLista(rlpBytes(compactar(fs[0].chave, true)), rlpBytes(fs[0].valor))
	}
	comum := 0
	primeira, ultima := fs[0].chave, fs[len(fs)-1].chave
	for primeira[comum] == ultima[comum] {
		comum++
	}
	if comum > 0 {
		return rlpLista(rlpBytes(compactar(primeira[:comum], false)), referencia(cortar(fs, comum)))
	}
	itens := make([][]byte, 17)
	for i := range itens {
		itens[i] = []byte{0x80}
	}
	for i := 0; i < len(fs); {
		j := i
		for j < len(fs) && fs[j].chave[0] == fs[i].chave[0] {
			j++
		}
		itens[fs[i].chave[0]] = referencia(cortar(fs[i:j], 1))
		i = j
	}
	return rlpLista(itens...)
}

func cortar(fs []folha, n int) []folha {
	r := make([]folha, len(fs))
	for i, f := range fs {
		r[i] = folha{f.chave[n:], f.valor}
	}
	return r
}

// referencia embute nós curtos e aponta os longos pelo hash.
func referencia(fs []folha) []byte {
	no := noDaArvore(fs)
	if len(no) < 32 {
		return no
	}
	h := Keccak(no)
	return rlpBytes(h[:])
}

func compactar(meios []byte, ehFolha bool) []byte {
	marca := byte(0)
	if ehFolha {
		marca = 2
	}
	if len(meios)%2 == 1 {
		meios = append([]byte{marca + 1}, meios...)
	} else {
		meios = append([]byte{marca, 0}, meios...)
	}
	r := make([]byte, len(meios)/2)
	for i := range r {
		r[i] = meios[2*i]<<4 | meios[2*i+1]
	}
	return r
}
