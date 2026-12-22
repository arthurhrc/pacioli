// Lastro acompanha uma rede de teste e credita pedidos pagos em stablecoin.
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

	"github.com/arthurhrc/lastro/internal/livro"
	"github.com/arthurhrc/lastro/internal/rede"
	"github.com/arthurhrc/lastro/internal/vigia"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	ctx, parar := signal.NotifyContext(context.Background(), os.Interrupt)
	defer parar()
	if err := rodar(ctx); err != nil {
		slog.Error("o Lastro parou", "erro", err)
		os.Exit(1)
	}
}

type config struct {
	bd, rpc, escuta     string
	token, fabrica      rede.Endereco
	inicio, confirmacao uint64
	intervalo           time.Duration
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
		n, e := strconv.ParseUint(texto(nome, padrao), 10, 32)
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

	srv := &http.Server{Addr: c.escuta, Handler: rotas(l, c.fabrica), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			cancelar(err)
		}
	}()
	defer srv.Close()

	v := &vigia.Vigia{No: rede.Conectar(c.rpc), Livro: l, Token: c.token, Inicio: c.inicio, MinConfirmacoes: c.confirmacao}
	slog.Info("acompanhando a rede", "escuta", c.escuta, "token", c.token.String())
	if err := v.Seguir(ctx, c.intervalo); err != nil {
		return err
	}
	if causa := context.Cause(ctx); !errors.Is(causa, context.Canceled) {
		return causa
	}
	return nil
}

func rotas(l *livro.Livro, fabrica rede.Endereco) http.Handler {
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
	return m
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
