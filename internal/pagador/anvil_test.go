package pagador

import (
	"context"
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/arthurhrc/pacioli/internal/apoio"
	"github.com/arthurhrc/pacioli/internal/livro"
	"github.com/arthurhrc/pacioli/internal/rede"
	"github.com/arthurhrc/pacioli/internal/vigia"
)

var ana = rede.Endereco{0xa4, 0xa}

// perdeRespostas entrega as transações e devolve erro nas primeiras n vezes.
type perdeRespostas struct {
	rede.NoDeEnvio
	n int
}

func (p *perdeRespostas) Enviar(ctx context.Context, crua []byte) error {
	err := p.NoDeEnvio.Enviar(ctx, crua)
	if p.n > 0 {
		p.n--
		return errors.New("conexão cortada")
	}
	return err
}

type mundo struct {
	t       *testing.T
	rede    *apoio.Anvil
	livro   *livro.Livro
	vigia   *vigia.Vigia
	pagador *Pagador
	relogio time.Time
}

// novoMundo recebe 100 de verdade, coleta para o Cofre e reserva 40 para a Ana.
func novoMundo(t *testing.T) *mundo {
	a := apoio.NovoAnvil(t)
	l, _ := apoio.Livro(t, urlBD)
	destino := rede.EnderecoDeDeposito(a.Fabrica, "A1")
	if err := l.CriarPedido(t.Context(), "A1", destino, big.NewInt(100)); err != nil {
		t.Fatal(err)
	}
	chave, err := rede.LerChave(apoio.ChaveDoOperador)
	if err != nil {
		t.Fatal(err)
	}
	cadeia, err := a.Cadeia(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	m := &mundo{t: t, rede: a, livro: l, relogio: time.Now()}
	m.vigia = &vigia.Vigia{No: a, Livro: l, Token: a.Token, Cofre: a.Cofre, MinConfirmacoes: 5}
	m.pagador = &Pagador{
		No: a.RPC, Livro: l, Chave: chave, Cofre: a.Cofre, Token: a.Token, Cadeia: cadeia,
		Paciencia: time.Minute, TaxaTeto: 1e12, Agora: func() time.Time { return m.relogio },
	}
	a.Pagar(destino, 100)
	a.Coletar("A1")
	a.Minerar(20)
	m.olhar()
	if err := l.Pedir(t.Context(), "P1", "A1", ana, big.NewInt(40)); err != nil {
		t.Fatal(err)
	}
	a.Chamar(nil, "evm_setAutomine", false)
	return m
}

func (m *mundo) olhar() {
	m.t.Helper()
	if err := m.vigia.Passo(m.t.Context()); err != nil {
		m.t.Fatal(err)
	}
}

func (m *mundo) enviar() {
	m.t.Helper()
	if err := m.pagador.Passo(m.t.Context()); err != nil {
		m.t.Log("envio: ", err)
	}
}

// terminar mostra blocos ao sistema até o pagamento encerrar.
func (m *mundo) terminar(estado string, ana_, pedido int64) *livro.Pagamento {
	m.t.Helper()
	var p *livro.Pagamento
	for range 30 {
		m.rede.Minerar(1)
		m.olhar()
		m.enviar()
		m.relogio = m.relogio.Add(20 * time.Second)
		var err error
		if p, err = m.livro.Pagamento(m.t.Context(), "P1"); err != nil {
			m.t.Fatal(err)
		}
		if p.Estado != "aberto" {
			break
		}
	}
	saldo := func(conta string) int64 {
		s, err := m.livro.Saldo(m.t.Context(), conta)
		if err != nil {
			m.t.Fatal(err)
		}
		return s.Int64()
	}
	if p.Estado != estado || m.rede.Saldo(ana) != ana_ || saldo("pedido:A1") != pedido || saldo("a_pagar:P1") != 0 {
		m.t.Fatalf("estado %s, Ana %d, pedido %d, a pagar %d; esperado %s, %d, %d, 0", p.Estado, m.rede.Saldo(ana),
			saldo("pedido:A1"), saldo("a_pagar:P1"), estado, ana_, pedido)
	}
	// O que o livro diz que está na rede é o que o Cofre tem.
	if naRede, cofre := -saldo("rede"), m.rede.Saldo(m.rede.Cofre); naRede != cofre {
		m.t.Fatalf("o livro conta %d na rede e o Cofre tem %d", naRede, cofre)
	}
	return p
}

func TestRespostaPerdidaNaoPagaDeNovo(t *testing.T) {
	m := novoMundo(t)
	m.pagador.No = &perdeRespostas{m.rede.RPC, 3}
	m.enviar()
	if p := m.terminar("pago", 40, 60); p.Tentativas != 1 {
		t.Errorf("%d transações assinadas para um pagamento sem atraso", p.Tentativas)
	}
}

func TestTransacaoPresaETrocadaPorTaxaMaior(t *testing.T) {
	m := novoMundo(t)
	m.enviar()
	m.rede.Chamar(nil, "anvil_setNextBlockBaseFeePerGas", "0x174876e800") // 100 gwei
	m.rede.Minerar(1)
	m.olhar()
	if m.rede.Saldo(ana) != 0 {
		t.Fatal("a primeira transação deveria ficar presa")
	}
	m.relogio = m.relogio.Add(2 * time.Minute)
	m.enviar()
	if p := m.terminar("pago", 40, 60); p.Tentativas < 2 {
		t.Errorf("%d tentativa, esperada uma substituição", p.Tentativas)
	}
}

func TestReorganizacaoDevolveOPagamentoParaAFila(t *testing.T) {
	m := novoMundo(t)
	m.enviar()
	m.rede.Minerar(2)
	m.olhar()
	p, err := m.livro.Pagamento(t.Context(), "P1")
	if err != nil || p.Bloco == nil || p.Estado != "aberto" || m.rede.Saldo(ana) != 40 {
		t.Fatalf("deveria estar em um bloco, ainda sem encerrar: %+v %v", p, err)
	}
	m.rede.Reorganizar(4, nil)
	m.olhar()
	if p, _ = m.livro.Pagamento(t.Context(), "P1"); p.Bloco != nil || m.rede.Saldo(ana) != 0 {
		t.Fatalf("a reorganização deveria ter desfeito o pagamento: %+v", p)
	}
	m.terminar("pago", 40, 60)
}

func TestCancelarPagamentoPreso(t *testing.T) {
	m := novoMundo(t)
	m.enviar()
	m.rede.Chamar(nil, "anvil_setNextBlockBaseFeePerGas", "0x174876e800")
	m.rede.Minerar(1)
	if ok, err := m.livro.Cancelar(t.Context(), "P1"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	m.enviar()
	m.terminar("cancelado", 0, 100)
}

func TestSaidaQueOLivroNaoMandouPara(t *testing.T) {
	m := novoMundo(t)
	estranho := *m.pagador
	outro, _ := apoio.Livro(t, urlBD) // outro sistema usando a mesma chave
	b := &rede.Bloco{Numero: 0, Hash: rede.Hash{1}}
	if err := errors.Join(
		outro.CriarPedido(t.Context(), "X", rede.Endereco{9}, big.NewInt(5)),
		outro.Aplicar(t.Context(), nil, b, m.rede.Token, []rede.Transferencia{{Para: rede.Endereco{9}, Valor: big.NewInt(5)}}, nil),
		outro.Finalizar(t.Context(), &livro.Ponta{Hash: b.Hash}, 0),
		outro.Pedir(t.Context(), "P9", "X", ana, big.NewInt(5)),
	); err != nil {
		t.Fatal(err)
	}
	estranho.Livro = outro
	if err := estranho.Passo(t.Context()); err != nil {
		t.Fatal(err)
	}
	m.rede.Minerar(1)
	if err := m.vigia.Passo(t.Context()); !errors.Is(err, livro.ErrSaidaEstranha) {
		t.Fatalf("erro %v", err)
	}
}
