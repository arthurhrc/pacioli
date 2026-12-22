package rede

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// RPC é um nó acessado por JSON-RPC sobre HTTP.
type RPC struct {
	URL  string
	HTTP http.Client
}

func Conectar(url string) *RPC {
	return &RPC{URL: url, HTTP: http.Client{Timeout: 15 * time.Second}}
}

func (r *RPC) Chamar(ctx context.Context, saida any, metodo string, params ...any) error {
	if params == nil {
		params = []any{}
	}
	corpo, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": metodo, "params": params})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", r.URL, bytes.NewReader(corpo))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := r.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var env struct {
		Result json.RawMessage
		Error  *struct {
			Code    int
			Message string
		}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256<<20)).Decode(&env); err != nil {
		return fmt.Errorf("%s: resposta ilegível (HTTP %d): %w", metodo, resp.StatusCode, err)
	}
	if env.Error != nil {
		return fmt.Errorf("%s: %s (%d)", metodo, env.Error.Message, env.Error.Code)
	}
	if saida == nil {
		return nil
	}
	return json.Unmarshal(env.Result, saida)
}

type quantidade uint64

func (q *quantidade) UnmarshalText(t []byte) error {
	s, ok := strings.CutPrefix(string(t), "0x")
	n, err := strconv.ParseUint(s, 16, 64)
	if !ok || err != nil {
		return fmt.Errorf("quantidade inválida: %q", t)
	}
	*q = quantidade(n)
	return nil
}

type dados []byte

func (d *dados) UnmarshalText(t []byte) (err error) {
	*d, err = lerHex(string(t))
	return
}

func (r *RPC) Bloco(ctx context.Context, ref string) (*Bloco, error) {
	var b *struct {
		Number       *quantidade
		Hash         *Hash
		ParentHash   *Hash
		ReceiptsRoot *Hash
	}
	if err := r.Chamar(ctx, &b, "eth_getBlockByNumber", ref, false); err != nil || b == nil {
		return nil, err
	}
	if b.Number == nil || b.Hash == nil || b.ParentHash == nil || b.ReceiptsRoot == nil {
		return nil, errors.New("eth_getBlockByNumber: cabeçalho incompleto")
	}
	return &Bloco{Numero: uint64(*b.Number), Hash: *b.Hash, Pai: *b.ParentHash, RaizRecibos: *b.ReceiptsRoot}, nil
}

func (r *RPC) Recibos(ctx context.Context, bloco Hash) ([]Recibo, error) {
	var rs []struct {
		Type              quantidade
		Status            quantidade
		CumulativeGasUsed quantidade
		LogsBloom         dados
		TransactionHash   Hash
		Logs              []struct {
			Address Endereco
			Topics  []Hash
			Data    dados
		}
	}
	if err := r.Chamar(ctx, &rs, "eth_getBlockReceipts", bloco.String()); err != nil {
		return nil, err
	}
	saida := make([]Recibo, len(rs))
	for i, x := range rs {
		saida[i] = Recibo{
			Tipo: byte(x.Type), Sucesso: x.Status == 1, GasAcumulado: uint64(x.CumulativeGasUsed),
			Bloom: x.LogsBloom, Tx: x.TransactionHash,
		}
		for _, l := range x.Logs {
			saida[i].Logs = append(saida[i].Logs, Log{l.Address, l.Topics, l.Data})
		}
	}
	return saida, nil
}
