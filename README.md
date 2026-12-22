# Pacioli

Recebe stablecoin sem creditar dinheiro que a rede ainda pode desfazer, e paga sem pagar duas vezes.

Uma blockchain às vezes troca os últimos blocos por outros. Um pagamento que já tinha confirmações some, e quem creditou na hora entregou o produto de graça. O Pacioli acompanha a rede, estorna o que sumiu e só dá por definitivo o que não volta mais.

Na hora de pagar, o risco se inverte: o nó não responde, o sistema tenta de novo e o dinheiro sai em dobro. O Pacioli pode repetir o envio quantas vezes precisar, porque o contrato aceita cada pagamento uma vez só.

> Projeto de estudo, para rede local e de testes. Não use com dinheiro real: a chave do operador fica em memória e os contratos não passaram por auditoria.

## O que o diferencia

**Ele não acredita no nó.** Para cada bloco, refaz a raiz dos recibos e compara com o cabeçalho. Evento escondido, repetido ou alterado não passa.

**O livro-razão não aceita correção.** São partidas dobradas no PostgreSQL. Um pagamento desfeito vira estorno, e o próprio banco recusa alteração ou transação que não soma zero.

**Ele é testado por um nó hostil.** Uma rede simulada reorganiza, mente e derruba o processo em cada ponto possível, com uma falha e depois com duas ao mesmo tempo. São 7.084 execuções na entrada de dinheiro e 10.972 na saída, sem quebra. Para saber se a busca funciona, os testes retiram uma defesa de cada vez e exigem que ela encontre o problema:

| Defesa retirada | Menor falha que quebra |
|---|---|
| conferir os recibos | o nó esconde o evento, ou repete |
| mínimo de confirmações | o nó mente que o bloco é definitivo **e** a rede reorganiza |
| recusa de id repetido no contrato | o nó adianta o nonce **e** subestima o gás: paga 80 no lugar de 40 |
| troca por taxa maior | a taxa da rede sobe e o pagamento nunca sai |

Para comparar, um pagador ingênuo, que pega o próximo nonce e tenta de novo quando dá erro, paga em dobro com uma única resposta perdida.

## Por que Pacioli

Luca Pacioli (c. 1447-1517) foi um frade e matemático italiano. Em 1494 ele publicou, em Veneza, uma das primeiras descrições impressas das partidas dobradas, o método que os mercadores da cidade usavam para que nenhum valor aparecesse ou sumisse sem explicação.

Este projeto aplica a mesma regra a uma rede que muda de ideia. Quando um bloco é desfeito, o crédito vira estorno, e nada é apagado.

## Rodar

Precisa de Go e do [Foundry](https://getfoundry.sh). O PostgreSQL dos testes é baixado na primeira vez.

```sh
go test ./...                                              # inclui Anvil e PostgreSQL de verdade
PACIOLI_FALHAS=2 go test ./internal/vigia ./internal/pagador -run NoHostil -v   # combina duas falhas, leva minutos
cd contratos && forge test
```

A página em `site/` mostra a ideia no navegador e está em https://pacioli.arthurcarvalho.dev.

### O serviço

| Variável | |
|---|---|
| `DATABASE_URL`, `RPC_URL` | PostgreSQL e nó Ethereum |
| `TOKEN`, `FABRICA` | endereços dos contratos |
| `BLOCO_INICIAL` | primeiro bloco a ler, padrão 0 |
| `MIN_CONFIRMACOES` | padrão 12, vale junto com o `finalized` do nó |
| `ESCUTA`, `INTERVALO_MS` | padrão `127.0.0.1:8080` e 2000 |
| `CHAVE_OPERADOR`, `COFRE` | ligam os pagamentos |
| `PACIENCIA_S`, `TAXA_TETO_GWEI` | quando trocar uma transação presa e até que preço, padrão 60 e 200 |

```sh
curl -X PUT localhost:8080/pedidos/A1 -d '{"valor":"100000000"}'
# {"id":"A1","endereco":"0x...","aConfirmar":"0","creditado":"0","pago":false,"depositos":[]}
```

Com os pagamentos ligados, o saldo definitivo de um pedido pode ser pago a alguém:

```sh
curl -X PUT localhost:8080/pagamentos/P1 -d '{"origem":"A1","destino":"0x...","valor":"40000000"}'
curl -X DELETE localhost:8080/pagamentos/P1   # pede o cancelamento; vale o que a rede aceitar primeiro
```

Repetir um `PUT` com os mesmos dados não cria nada novo.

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
- `internal/pagador`: envia, reenvia e aumenta a taxa. Nunca conclui que pagou; isso vem do evento provado.
- `internal/ingenua`: as versões que perdem dinheiro, para comparar.
- `internal/hostil`: rede simulada e a busca da menor falha.
- `contratos`: um endereço de depósito por pedido, calculado antes de gastar gás (CREATE2). Qualquer um pode coletar, mas só para o `Cofre`, que paga ou cancela cada saída uma única vez.

Se a rede desfizer algo já definitivo, ou mostrar uma saída que o livro não mandou, o serviço para em vez de decidir sozinho.

## Limites

- A prova liga os eventos ao cabeçalho, não o cabeçalho ao consenso. Um nó que inventa uma cadeia inteira engana o Pacioli. Use um nó próprio.
- O nó precisa oferecer `eth_getBlockReceipts`.
- Redes com recibos de formato próprio, como os depósitos do OP Stack, não são suportadas.
- O operador do `Cofre` é fixo. Perder a chave dele prende o saldo.
- Tokens que cobram taxa na transferência ou mudam saldos sozinhos não são suportados.

As decisões de projeto estão no [PLANO.md](PLANO.md).

MIT
