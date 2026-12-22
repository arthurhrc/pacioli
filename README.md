# Lastro

Recebe stablecoin sem creditar dinheiro que a rede ainda pode desfazer.

Uma blockchain às vezes troca os últimos blocos por outros. Um pagamento que já tinha confirmações some, e quem creditou na hora entregou o produto de graça. O Lastro acompanha a rede, estorna o que sumiu e só dá por definitivo o que não volta mais.

> Projeto de estudo, para rede local e de testes. Não guarda chaves nem dinheiro real.

## O que o diferencia

**Ele não acredita no nó.** Para cada bloco, refaz a raiz dos recibos e compara com o cabeçalho. Evento escondido, repetido ou alterado não passa.

**O livro-razão não aceita correção.** São partidas dobradas no PostgreSQL. Um pagamento desfeito vira estorno, e o próprio banco recusa alteração ou transação que não soma zero.

**Ele é testado por um nó hostil.** Uma rede simulada reorganiza, mente e derruba o processo em cada ponto possível, com uma falha e depois com duas ao mesmo tempo. São 7.084 execuções, sem quebra. Para saber se a busca funciona, os testes retiram uma defesa de cada vez e exigem que ela encontre o problema:

| Defesa retirada | Menor falha que quebra |
|---|---|
| conferir os recibos | o nó esconde o evento, ou repete |
| mínimo de confirmações | o nó mente que o bloco é definitivo **e** a rede reorganiza |

## Rodar

Precisa de Go e do [Foundry](https://getfoundry.sh). O PostgreSQL dos testes é baixado na primeira vez.

```sh
go test ./...                                              # inclui Anvil e PostgreSQL de verdade
LASTRO_FALHAS=2 go test ./internal/vigia -run Hostil -v    # todas as combinações de duas falhas
cd contratos && forge test
```

A página em `site/` mostra a ideia no navegador. Basta servir a pasta, por exemplo com `npx serve site`.

### O serviço

| Variável | |
|---|---|
| `DATABASE_URL`, `RPC_URL` | PostgreSQL e nó Ethereum |
| `TOKEN`, `FABRICA` | endereços dos contratos |
| `BLOCO_INICIAL` | primeiro bloco a ler, padrão 0 |
| `MIN_CONFIRMACOES` | padrão 12, vale junto com o `finalized` do nó |
| `ESCUTA`, `INTERVALO_MS` | padrão `127.0.0.1:8080` e 2000 |

```sh
curl -X PUT localhost:8080/pedidos/A1 -d '{"valor":"100000000"}'
# {"id":"A1","endereco":"0x...","aConfirmar":"0","creditado":"0","pago":false,"depositos":[]}
```

A API não tem autenticação e por isso só escuta na própria máquina.

## Como funciona

```
nó Ethereum ──> vigia ──> livro (PostgreSQL) ──> API de pedidos
                  │ confere pai e recibos de cada bloco
                  │ hash diferente? volta ao ancestral comum e estorna
                  └ finalized + mínimo de confirmações? credita
```

- `internal/rede`: cliente JSON-RPC e a prova dos recibos (RLP e árvore de Merkle-Patricia).
- `internal/vigia`: acompanha a cadeia.
- `internal/livro`: livro-razão. Cada bloco entra em uma transação só.
- `internal/hostil`: rede simulada e a busca da menor falha.
- `contratos`: um endereço de depósito por pedido, calculado antes de gastar gás (CREATE2). Qualquer um pode coletar, mas só para o cofre.

Se a rede desfizer algo já definitivo, o serviço para em vez de decidir sozinho.

## Limites

- A prova liga os eventos ao cabeçalho, não o cabeçalho ao consenso. Um nó que inventa uma cadeia inteira engana o Lastro. Use um nó próprio.
- O nó precisa oferecer `eth_getBlockReceipts`.
- Redes com recibos de formato próprio, como os depósitos do OP Stack, não são suportadas.
- Tokens que cobram taxa na transferência ou mudam saldos sozinhos não são suportados.

O que vem a seguir está no [PLANO.md](PLANO.md).

MIT
