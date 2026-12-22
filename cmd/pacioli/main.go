// Pacioli acompanha uma rede de teste, credita pedidos pagos em stablecoin e paga
// a partir desse saldo.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"time"

	"github.com/arthurhrc/pacioli/internal/livro"
	"github.com/arthurhrc/pacioli/internal/pagador"
	"github.com/arthurhrc/pacioli/internal/rede"
	"github.com/arthurhrc/pacioli/internal/vigia"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	ctx, parar := signal.NotifyContext(context.Background(), os.Interrupt)
	defer parar()
	if err := rodar(ctx); err != nil {
		slog.Error("o Pacioli parou", "erro", err)
		os.Exit(1)
	}
}

type config struct {
	bd, rpc, escuta     string
	token, fabrica      rede.Endereco
	inicio, confirmacao uint64
	intervalo           time.Duration

	// Só quando há pagamentos a fazer.
	chave     *rede.Chave
	cofre     rede.Endereco
	paciencia time.Duration
	teto      uint64
}

func lerConfig() (c config, err error) {
	texto := func(nome, padrao string) string {
		v := os.Getenv(nome)
		if v == "" {
			v = padrao
		}
		if v == "" {
			err = errors.Join(err, fmt.Errorf("defina %s", nome))
		}
		return v
	}
	numero := func(nome, padrao string) uint64 {
		n, e := strconv.ParseUint(texto(nome, padrao), 10, 48)
		if e != nil {
			err = errors.Join(err, fmt.Errorf("%s: %w", nome, e))
		}
		return n
	}
	endereco := func(nome string) (e rede.Endereco) {
		if v := texto(nome, ""); v != "" {
			if erro := e.UnmarshalText([]byte(v)); erro != nil {
				err = errors.Join(err, fmt.Errorf("%s: %w", nome, erro))
			}
		}
		return
	}
	c = config{
		bd: texto("DATABASE_URL", ""), rpc: texto("RPC_URL", ""), escuta: texto("ESCUTA", "127.0.0.1:8080"),
		token: endereco("TOKEN"), fabrica: endereco("FABRICA"),
		inicio: numero("BLOCO_INICIAL", "0"), confirmacao: numero("MIN_CONFIRMACOES", "12"),
		intervalo: time.Duration(numero("INTERVALO_MS", "2000")) * time.Millisecond,
	}
	if v := os.Getenv("CHAVE_OPERADOR"); v != "" {
		var e error
		if c.chave, e = rede.LerChave(v); e != nil {
			err = errors.Join(err, fmt.Errorf("CHAVE_OPERADOR: %w", e))
		}
		c.cofre = endereco("COFRE")
		c.paciencia = time.Duration(numero("PACIENCIA_S", "60")) * time.Second
		c.teto = numero("TAXA_TETO_GWEI", "200") * 1e9
	}
	if err == nil && c.intervalo == 0 {
		err = errors.New("INTERVALO_MS precisa ser maior que zero")
	}
	return
}

func rodar(ctx context.Context) error {
	c, err := lerConfig()
	if err != nil {
		return err
	}
	bd, err := pgxpool.New(ctx, c.bd)
	if err != nil {
		return err
	}
	defer bd.Close()
	l, err := livro.Abrir(ctx, bd)
	if err != nil {
		return err
	}
	ctx, cancelar := context.WithCancelCause(ctx)
	defer cancelar(nil)

	no := rede.Conectar(c.rpc)
	v := &vigia.Vigia{No: no, Livro: l, Token: c.token, Cofre: c.cofre, Inicio: c.inicio, MinConfirmacoes: c.confirmacao}
	var tarefas []func(context.Context) error
	if c.chave != nil {
		cadeia, err := no.Cadeia(ctx)
		if err != nil {
			return err
		}
		p := &pagador.Pagador{
			No: no, Livro: l, Chave: c.chave, Cofre: c.cofre, Token: c.token, Cadeia: cadeia,
			Paciencia: c.paciencia, TaxaTeto: c.teto, Agora: time.Now,
		}
		tarefas = append(tarefas, p.Passo)
	}

	srv := &http.Server{Addr: c.escuta, Handler: rotas(l, c.fabrica, c.chave != nil), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			cancelar(err)
		}
	}()
	defer srv.Close()

	slog.Info("acompanhando a rede", "escuta", c.escuta, "token", c.token.String(), "paga", c.chave != nil)
	if err := v.Seguir(ctx, c.intervalo, tarefas...); err != nil {
		return err
	}
	if causa := context.Cause(ctx); !errors.Is(causa, context.Canceled) {
		return causa
	}
	return nil
}

func rotas(l *livro.Livro, fabrica rede.Endereco, paga bool) http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("PUT /pedidos/{id}", func(w http.ResponseWriter, r *http.Request) {
		var corpo struct{ Valor string }
		id := r.PathValue("id")
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&corpo)
		valor, ok := new(big.Int).SetString(corpo.Valor, 10)
		if err != nil || !ok || valor.Sign() <= 0 || valor.BitLen() > 256 || len(id) > 100 {
			responder(w, 400, map[string]string{"erro": "informe valor como texto, na menor unidade do token"})
			return
		}
		switch err := l.CriarPedido(r.Context(), id, rede.EnderecoDeDeposito(fabrica, id), valor); {
		case errors.Is(err, livro.ErrPedido):
			responder(w, 409, map[string]string{"erro": err.Error()})
		case err != nil:
			falhou(w, err)
		default:
			mostrar(w, r, l, id)
		}
	})
	m.HandleFunc("GET /pedidos/{id}", func(w http.ResponseWriter, r *http.Request) {
		mostrar(w, r, l, r.PathValue("id"))
	})
	if paga {
		rotasDePagamento(m, l)
	}
	return m
}

func rotasDePagamento(m *http.ServeMux, l *livro.Livro) {
	mostrar := func(w http.ResponseWriter, r *http.Request) {
		p, err := l.Pagamento(r.Context(), r.PathValue("id"))
		switch {
		case err != nil:
			falhou(w, err)
		case p == nil:
			responder(w, 404, map[string]string{"erro": "pagamento não encontrado"})
		default:
			responder(w, 200, p)
		}
	}
	m.HandleFunc("GET /pagamentos/{id}", mostrar)
	m.HandleFunc("PUT /pagamentos/{id}", func(w http.ResponseWriter, r *http.Request) {
		var corpo struct {
			Origem, Valor string
			Destino       rede.Endereco
		}
		id := r.PathValue("id")
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&corpo)
		valor, ok := new(big.Int).SetString(corpo.Valor, 10)
		if err != nil || !ok || valor.Sign() <= 0 || valor.BitLen() > 256 || len(id) > 100 || corpo.Destino == (rede.Endereco{}) {
			responder(w, 400, map[string]string{"erro": "informe origem, destino e valor, este como texto na menor unidade do token"})
			return
		}
		switch err := l.Pedir(r.Context(), id, corpo.Origem, corpo.Destino, valor); {
		case errors.Is(err, livro.ErrPagamento), errors.Is(err, livro.ErrSaldo):
			responder(w, 409, map[string]string{"erro": err.Error()})
		case err != nil:
			falhou(w, err)
		default:
			mostrar(w, r)
		}
	})
	m.HandleFunc("DELETE /pagamentos/{id}", func(w http.ResponseWriter, r *http.Request) {
		if _, err := l.Cancelar(r.Context(), r.PathValue("id")); err != nil {
			falhou(w, err)
			return
		}
		mostrar(w, r)
	})
}

func mostrar(w http.ResponseWriter, r *http.Request, l *livro.Livro, id string) {
	p, err := l.Pedido(r.Context(), id)
	switch {
	case err != nil:
		falhou(w, err)
	case p == nil:
		responder(w, 404, map[string]string{"erro": "pedido não encontrado"})
	default:
		responder(w, 200, p)
	}
}

func falhou(w http.ResponseWriter, err error) {
	slog.Error("requisição", "erro", err)
	responder(w, 500, map[string]string{"erro": "erro interno"})
}

func responder(w http.ResponseWriter, status int, corpo any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(corpo)
}
