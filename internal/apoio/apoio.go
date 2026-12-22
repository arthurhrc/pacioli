// Package apoio sobe PostgreSQL e Anvil de verdade para os testes.
package apoio

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arthurhrc/pacioli/internal/livro"
	"github.com/arthurhrc/pacioli/internal/rede"
	pg "github.com/fergusstrange/embedded-postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Porta devolve uma porta livre.
func Porta() int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// Postgres devolve um endereço de conexão. PACIOLI_TESTE_BD usa um servidor que
// já existe; sem ela, sobe um servidor temporário.
func Postgres() (url string, parar func(), err error) {
	if url := os.Getenv("PACIOLI_TESTE_BD"); url != "" {
		return url, func() {}, nil
	}
	pasta, err := os.MkdirTemp("", "pacioli-pg-")
	if err != nil {
		return "", nil, err
	}
	p := Porta()
	s := pg.NewDatabase(pg.DefaultConfig().Version(pg.V17).Port(uint32(p)).RuntimePath(pasta).
		Encoding("UTF8").Locale("C").Logger(io.Discard).StartTimeout(time.Minute).
		StartParameters(map[string]string{"fsync": "off", "max_connections": "200"}))
	if err := s.Start(); err != nil {
		return "", nil, err
	}
	url = fmt.Sprintf("postgres://postgres:postgres@127.0.0.1:%d/postgres?sslmode=disable", p)
	return url, func() { _ = s.Stop(); _ = os.RemoveAll(pasta) }, nil
}

var aoSair []func()

// Rodar sobe o banco em volta dos testes de um pacote.
func Rodar(m *testing.M, url *string) {
	u, parar, err := Postgres()
	if err != nil {
		fmt.Fprintln(os.Stderr, "postgres:", err)
		os.Exit(1)
	}
	*url = u
	codigo := m.Run()
	parar()
	for _, f := range aoSair {
		f()
	}
	os.Exit(codigo)
}

var serie atomic.Int64

// Conexao abre um esquema vazio, isolado dos outros testes.
func Conexao(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	nome := fmt.Sprintf("t%d_%d", os.Getpid(), serie.Add(1))
	cfg.MaxConns = 4
	cfg.ConnConfig.RuntimeParams["search_path"] = nome
	bd, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if _, err = bd.Exec(ctx, "create schema "+nome); err != nil {
		bd.Close()
		return nil, err
	}
	return bd, nil
}

func Livro(t *testing.T, url string) (*livro.Livro, *pgxpool.Pool) {
	t.Helper()
	bd, err := Conexao(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(bd.Close)
	l, err := livro.Abrir(t.Context(), bd)
	if err != nil {
		t.Fatal(err)
	}
	return l, bd
}

// LivroZerado esvazia o livro e cria o pedido A1, de valor 100. É mais barato
// que criar um esquema por execução.
func LivroZerado(ctx context.Context, bd *pgxpool.Pool, destino rede.Endereco) (*livro.Livro, error) {
	// Como réplica, o PostgreSQL não dispara os gatilhos que protegem o livro.
	_, err := bd.Exec(ctx, `begin; set local session_replication_role = replica;
		delete from lancamento; delete from transacao; delete from tentativa; delete from pagamento; delete from deposito; delete from bloco; delete from pedido; commit`)
	if err != nil {
		return nil, err
	}
	l := livro.Novo(bd)
	return l, l.CriarPedido(ctx, "A1", destino, big.NewInt(100))
}

// Status faz uma requisição direto no handler.
func Status(h http.Handler, metodo, rota, corpo string) int {
	r := httptest.NewRecorder()
	h.ServeHTTP(r, httptest.NewRequest(metodo, rota, strings.NewReader(corpo)))
	return r.Code
}

// ChaveDoOperador é a segunda conta de teste do Anvil, pública e sem valor. A
// primeira faz as outras transações, para os nonces não se misturarem.
const ChaveDoOperador = "0x59c6995e998f97a5a0044966f0945389dc9e86dae88c7a8412f4603b6b78690d"

// Anvil é uma rede local com a Ficha e a Fábrica publicadas.
type Anvil struct {
	*rede.RPC
	t              *testing.T
	Conta          rede.Endereco
	Token, Fabrica rede.Endereco
	Cofre          rede.Endereco
}

func NovoAnvil(t *testing.T) *Anvil {
	t.Helper()
	exe, err := exec.LookPath("anvil")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("anvil não encontrado")
		}
		t.Skip("anvil não encontrado; instale o Foundry para rodar este teste")
	}
	p := Porta()
	cmd := exec.Command(exe, "--port", fmt.Sprint(p), "--silent", "--slots-in-an-epoch", "4")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	a := &Anvil{RPC: rede.Conectar(fmt.Sprintf("http://127.0.0.1:%d", p)), t: t}
	var contas []rede.Endereco
	for i := 0; ; i++ {
		if err = a.RPC.Chamar(t.Context(), &contas, "eth_accounts"); err == nil {
			break
		}
		if i == 200 {
			t.Fatal("anvil não respondeu: ", err)
		}
		time.Sleep(25 * time.Millisecond)
	}
	a.Conta = contas[0]
	a.Token = a.publicar("Ficha", palavra(big.NewInt(1_000_000_000_000)))
	a.Cofre = a.publicar("Cofre", make([]byte, 12), contas[1][:])
	a.Fabrica = a.publicar("Fabrica", make([]byte, 12), a.Cofre[:])
	return a
}

// compilados gera os contratos em uma pasta do próprio processo. Reaproveitar
// contratos/out deixaria um artefato velho passar por atual.
var compilados = sync.OnceValues(func() (string, error) {
	_, aqui, _, _ := runtime.Caller(0)
	pasta, err := os.MkdirTemp("", "pacioli-contratos-")
	if err != nil {
		return "", err
	}
	aoSair = append(aoSair, func() { _ = os.RemoveAll(pasta) })
	saida, err := exec.Command("forge", "build", "--root", filepath.Join(filepath.Dir(aqui), "..", "..", "contratos"),
		"--skip", "test", "--out", filepath.Join(pasta, "out"), "--cache-path", filepath.Join(pasta, "cache")).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("forge build: %w\n%s", err, saida)
	}
	return filepath.Join(pasta, "out"), nil
})

func palavra(n *big.Int) []byte { return n.FillBytes(make([]byte, 32)) }

func (a *Anvil) publicar(contrato string, args ...[]byte) rede.Endereco {
	a.t.Helper()
	pasta, err := compilados()
	if err != nil {
		a.t.Fatal(err)
	}
	conteudo, err := os.ReadFile(filepath.Join(pasta, contrato+".sol", contrato+".json"))
	if err != nil {
		a.t.Fatal(err)
	}
	var j struct{ Bytecode struct{ Object string } }
	if err := json.Unmarshal(conteudo, &j); err != nil {
		a.t.Fatal(err)
	}
	codigo := j.Bytecode.Object
	for _, x := range args {
		codigo += fmt.Sprintf("%x", x)
	}
	var e rede.Endereco
	if err := e.UnmarshalText([]byte(a.minerada(a.Enviar(map[string]any{"data": codigo})).ContractAddress)); err != nil {
		a.t.Fatal(err)
	}
	return e
}

// Chamar é o RPC cru, falhando o teste em caso de erro.
func (a *Anvil) Chamar(saida any, metodo string, params ...any) {
	a.t.Helper()
	if err := a.RPC.Chamar(a.t.Context(), saida, metodo, params...); err != nil {
		a.t.Fatal(err)
	}
}

func dadosDaChamada(funcao string, args ...[]byte) string {
	s := rede.Keccak([]byte(funcao))
	d := fmt.Sprintf("0x%x", s[:4])
	for _, x := range args {
		d += fmt.Sprintf("%064x", x)
	}
	return d
}

func (a *Anvil) ler(saida any, contrato rede.Endereco, funcao string, args ...[]byte) {
	a.t.Helper()
	a.Chamar(saida, "eth_call", map[string]any{"to": contrato.String(), "data": dadosDaChamada(funcao, args...)}, "latest")
}

// Enviar manda uma transação da conta de teste e devolve o hash.
func (a *Anvil) Enviar(tx map[string]any) (h rede.Hash) {
	a.t.Helper()
	tx["from"] = a.Conta.String()
	a.Chamar(&h, "eth_sendTransaction", tx)
	return
}

type recibo struct{ Status, ContractAddress string }

// minerada espera a transação entrar em um bloco. O Anvil pode responder ao
// envio antes disso, e um anvil_mine logo depois criaria blocos sem ela.
func (a *Anvil) minerada(tx rede.Hash) *recibo {
	a.t.Helper()
	for range 400 {
		var r *recibo
		a.Chamar(&r, "eth_getTransactionReceipt", tx.String())
		if r != nil {
			if r.Status != "0x1" {
				a.t.Fatalf("a transação %s falhou", tx)
			}
			return r
		}
		time.Sleep(5 * time.Millisecond)
	}
	a.t.Fatalf("a transação %s não foi minerada", tx)
	return nil
}

// Transferencia monta a transação que paga em fichas.
func (a *Anvil) Transferencia(para rede.Endereco, valor int64) map[string]any {
	return map[string]any{
		"from": a.Conta.String(), "to": a.Token.String(), "gas": "0x186a0",
		"data": dadosDaChamada("transfer(address,uint256)", para[:], palavra(big.NewInt(valor))),
	}
}

func (a *Anvil) Pagar(para rede.Endereco, valor int64) {
	a.t.Helper()
	a.minerada(a.Enviar(a.Transferencia(para, valor)))
}

func (a *Anvil) Coletar(pedido string) {
	a.t.Helper()
	sal := rede.SalDoPedido(pedido)
	a.minerada(a.Enviar(map[string]any{"to": a.Fabrica.String(), "data": dadosDaChamada("coletar(bytes32,address)", sal[:], a.Token[:])}))
}

func (a *Anvil) Minerar(n int) { a.t.Helper(); a.Chamar(nil, "anvil_mine", n) }

// Reorganizar troca os últimos blocos. Cada transação extra entra no bloco novo
// de posição i, a partir de zero.
func (a *Anvil) Reorganizar(profundidade int, extras map[int]map[string]any) {
	a.t.Helper()
	pares := [][]any{}
	for i, tx := range extras {
		pares = append(pares, []any{tx, i})
	}
	a.Chamar(nil, "anvil_reorg", profundidade, pares)
}

func (a *Anvil) Saldo(de rede.Endereco) int64 {
	a.t.Helper()
	var h rede.Hash
	a.ler(&h, a.Token, "balanceOf(address)", de[:])
	return new(big.Int).SetBytes(h[:]).Int64()
}

// Endereco pergunta ao contrato o endereço do pedido.
func (a *Anvil) Endereco(pedido string) (e rede.Endereco) {
	a.t.Helper()
	var h rede.Hash
	sal := rede.SalDoPedido(pedido)
	a.ler(&h, a.Fabrica, "endereco(bytes32)", sal[:])
	copy(e[:], h[12:])
	return
}
