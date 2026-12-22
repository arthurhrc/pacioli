package vigia

import (
	"math/big"
	"testing"

	"github.com/arthurhrc/lastro/internal/apoio"
	"github.com/arthurhrc/lastro/internal/ingenua"
	"github.com/arthurhrc/lastro/internal/livro"
	"github.com/arthurhrc/lastro/internal/rede"
)

var urlBD string

func TestMain(m *testing.M) { apoio.Rodar(m, &urlBD) }

type cenario struct {
	t        *testing.T
	rede     *apoio.Anvil
	lastro   *Vigia
	ingenua  *ingenua.Loja
	endereco rede.Endereco
}

func novoCenario(t *testing.T) *cenario {
	a := apoio.NovoAnvil(t)
	l, _ := apoio.Livro(t, urlBD)
	e := rede.EnderecoDeDeposito(a.Fabrica, a.HashDoDeposito, "A1")
	if e != a.Endereco("A1") {
		t.Fatalf("o endereço calculado %s difere do contrato %s", e, a.Endereco("A1"))
	}
	if err := l.CriarPedido(t.Context(), "A1", e, big.NewInt(100)); err != nil {
		t.Fatal(err)
	}
	a.Minerar(3)
	return &cenario{
		t: t, rede: a, endereco: e,
		lastro:  &Vigia{No: a, Livro: l, Token: a.Token, MinConfirmacoes: 5},
		ingenua: &ingenua.Loja{No: a, Token: a.Token, Recebe: e},
	}
}

func (c *cenario) passo() {
	c.t.Helper()
	if err := c.lastro.Passo(c.t.Context()); err != nil {
		c.t.Fatal(err)
	}
	if err := c.ingenua.Passo(c.t.Context()); err != nil {
		c.t.Fatal(err)
	}
}

func (c *cenario) conferir(quando string, ingenua, aConfirmar, creditado int64) *livro.Pedido {
	c.t.Helper()
	i, _ := c.ingenua.Creditado(c.t.Context())
	p, err := c.lastro.Livro.Pedido(c.t.Context(), "A1")
	if err != nil {
		c.t.Fatal(err)
	}
	if i.Int64() != ingenua || p.AConfirmar != big.NewInt(aConfirmar).String() || p.Creditado != big.NewInt(creditado).String() {
		c.t.Fatalf("%s: ingênua %s, a confirmar %s, creditado %s; esperado %d, %d, %d",
			quando, i, p.AConfirmar, p.Creditado, ingenua, aConfirmar, creditado)
	}
	return p
}

// O motivo do projeto: o pagamento some, a ingênua fica com um crédito sem
// dinheiro e o Lastro estorna.
func TestReorganizacaoApagaPagamento(t *testing.T) {
	c := novoCenario(t)
	c.rede.Pagar(c.endereco, 100)
	c.rede.Minerar(2)
	c.passo()
	c.conferir("pago", 100, 100, 0)

	c.rede.Reorganizar(4, nil)
	if s := c.rede.Saldo(c.endereco); s != 0 {
		t.Fatalf("a reorganização deveria apagar o pagamento, saldo %d", s)
	}
	c.passo()
	c.conferir("reorganizado", 100, 0, 0)

	// O cliente paga de novo, agora para valer.
	c.rede.Pagar(c.endereco, 100)
	c.rede.Minerar(20)
	c.passo()
	p := c.conferir("pago de novo", 200, 0, 100)
	if s := c.rede.Saldo(c.endereco); s != 100 || !p.Pago {
		t.Fatalf("na rede há %d, pedido pago = %v", s, p.Pago)
	}
	if len(p.Depositos) != 2 || p.Depositos[0].Estado != "desfeito" || p.Depositos[1].Estado != "definitivo" {
		t.Fatalf("o histórico deveria mostrar o desfeito e o definitivo: %+v", p.Depositos)
	}
}

func TestPagamentoVoltaEmOutroBloco(t *testing.T) {
	c := novoCenario(t)
	c.rede.Pagar(c.endereco, 100)
	c.rede.Minerar(2)
	c.passo()
	c.rede.Reorganizar(4, map[int]map[string]any{2: c.rede.Transferencia(c.endereco, 100)})
	c.rede.Minerar(20)
	c.passo()
	c.conferir("voltou", 100, 0, 100)
}

func TestColetaNaoMexeNoCredito(t *testing.T) {
	c := novoCenario(t)
	c.rede.Pagar(c.endereco, 100)
	c.rede.Coletar("A1")
	c.rede.Coletar("A1")
	c.rede.Minerar(20)
	c.passo()
	c.conferir("coletado", 100, 0, 100)
	if d, k := c.rede.Saldo(c.endereco), c.rede.Saldo(c.rede.Cofre); d != 0 || k != 100 {
		t.Fatalf("depósito %d, cofre %d", d, k)
	}
}
