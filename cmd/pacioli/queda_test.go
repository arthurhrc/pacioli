package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arthurhrc/pacioli/internal/apoio"
	"github.com/arthurhrc/pacioli/internal/livro"
	"github.com/arthurhrc/pacioli/internal/rede"
)

var urlBD string

func TestMain(m *testing.M) { apoio.Rodar(m, &urlBD) }

// O processo é morto sem aviso várias vezes enquanto lê a rede, com uma
// reorganização no meio. No fim, cada pagamento vale exatamente uma vez.
func TestMorteDoProcesso(t *testing.T) {
	a := apoio.NovoAnvil(t)
	_, bd := apoio.Livro(t, urlBD)
	exe := filepath.Join(t.TempDir(), "pacioli.exe")
	if saida, err := exec.Command("go", "build", "-o", exe, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, saida)
	}
	u, err := url.Parse(urlBD)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", bd.Config().ConnConfig.RuntimeParams["search_path"])
	u.RawQuery = q.Encode()
	base := ""
	subir := func() *exec.Cmd {
		escuta := fmt.Sprintf("127.0.0.1:%d", apoio.Porta())
		base = "http://" + escuta
		cmd := exec.Command(exe)
		cmd.Env = append(os.Environ(), "DATABASE_URL="+u.String(), "RPC_URL="+a.URL, "ESCUTA="+escuta,
			"TOKEN="+a.Token.String(), "FABRICA="+a.Fabrica.String(), "MIN_CONFIRMACOES=5", "INTERVALO_MS=10")
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		return cmd
	}
	chamar := func(metodo, corpo string) (p livro.Pedido) {
		t.Helper()
		limite := time.Now().Add(15 * time.Second)
		for {
			req, _ := http.NewRequestWithContext(t.Context(), metodo, base+"/pedidos/A1", strings.NewReader(corpo))
			r, err := http.DefaultClient.Do(req)
			if err == nil {
				defer r.Body.Close()
				if r.StatusCode != 200 {
					t.Fatalf("%s: HTTP %d", metodo, r.StatusCode)
				}
				if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
					t.Fatal(err)
				}
				return p
			}
			if time.Now().After(limite) {
				t.Fatal(err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	cmd := subir()
	p := chamar("PUT", `{"valor":"300"}`)
	if p.Endereco != a.Endereco("A1").String() {
		t.Fatalf("endereço %s, o contrato diz %s", p.Endereco, a.Endereco("A1"))
	}
	var destino rede.Endereco
	if err := destino.UnmarshalText([]byte(p.Endereco)); err != nil {
		t.Fatal(err)
	}
	for i := range 12 {
		if i%4 == 0 {
			a.Pagar(destino, 100)
		}
		if i == 6 {
			a.Reorganizar(3, nil) // apaga o segundo pagamento
			a.Pagar(destino, 100)
		}
		a.Minerar(5)
		time.Sleep(time.Duration(i*7) * time.Millisecond)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		cmd = subir()
	}
	a.Minerar(20)
	naRede := a.Saldo(destino)
	limite := time.Now().Add(20 * time.Second)
	for {
		p = chamar("GET", "")
		if p.Creditado == fmt.Sprint(naRede) && p.AConfirmar == "0" {
			break
		}
		if time.Now().After(limite) {
			t.Fatalf("na rede há %d; livro: %+v", naRede, p)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if naRede < 300 || !p.Pago {
		t.Fatalf("cenário fraco: %d na rede, pago %v", naRede, p.Pago)
	}
}

func TestPedidoNaAPI(t *testing.T) {
	l, _ := apoio.Livro(t, urlBD)
	api := rotas(l, rede.Endereco{1}, true)
	for _, c := range []struct {
		metodo, rota, corpo string
		status              int
	}{
		{"GET", "/pedidos/A1", "", 404},
		{"PUT", "/pedidos/A1", `{"valor":"100"}`, 200},
		{"PUT", "/pedidos/A1", `{"valor":"100"}`, 200},
		{"PUT", "/pedidos/A1", `{"valor":"200"}`, 409},
		{"PUT", "/pedidos/A2", `{"valor":"-1"}`, 400},
		{"PUT", "/pedidos/A2", `{"valor":"1.5"}`, 400},
		{"PUT", "/pedidos/A2", `{"valor":100}`, 400},
		{"PUT", "/pedidos/A2", `nada`, 400},
		{"GET", "/pedidos/A1", "", 200},
		{"GET", "/pagamentos/P1", "", 404},
		{"DELETE", "/pagamentos/P1", "", 404},
		{"PUT", "/pagamentos/P1", `{"origem":"A1","destino":"0x00000000000000000000000000000000000000a4","valor":"40"}`, 409},
		{"PUT", "/pagamentos/P1", `{"origem":"A1","destino":"0xa4","valor":"40"}`, 400},
		{"PUT", "/pagamentos/P1", `{"origem":"A1","valor":"40"}`, 400},
	} {
		if s := apoio.Status(api, c.metodo, c.rota, c.corpo); s != c.status {
			t.Errorf("%s %s %s: %d, esperado %d", c.metodo, c.rota, c.corpo, s, c.status)
		}
	}
}
