# Lastro

Receber e pagar em stablecoin sem creditar o que a rede pode desfazer e sem pagar duas vezes.

## O problema

Uma blockchain pode trocar os últimos blocos por outros. Um pagamento que já tinha confirmações deixa de existir, e quem creditou na hora ficou sem o dinheiro. Na saída o risco é o contrário: o nó não responde, o sistema tenta de novo e paga em dobro.

## A promessa

1. Para cada valor creditado como definitivo existe uma transferência na cadeia atual, e nenhuma é creditada duas vezes.
2. Cada pagamento pedido sai no máximo uma vez, e o livro só o dá por pago quando a rede prova.

As duas valem com reorganização, nó que mente, evento repetido, resposta perdida e processo que cai no meio.

## Etapas

- [x] 1. Loja ingênua perde dinheiro em uma reorganização real no Anvil, e o Lastro não.
- [x] 2. Livro-razão imutável, estados, API e morte do processo no meio do trabalho.
- [x] 3. Contratos de depósito com testes de invariante.
- [x] 4. Nó hostil e busca da menor falha.
- [x] 5. Página e README.
- [x] 6. Saída de dinheiro.

## Decisões

- **Provar em vez de confiar.** O serviço refaz a raiz dos recibos de cada bloco e compara com o cabeçalho. Evento omitido, repetido ou alterado não passa.
- **Só o hash identifica um bloco.** O número continua igual depois de uma troca.
- **Definitivo exige duas fontes:** o `finalized` do nó e um mínimo de confirmações. A exploração mostrou que, sem o mínimo, bastam duas falhas para creditar dinheiro que some.
- **O livro só cresce.** Estorno é lançamento novo. O banco recusa alteração e transação que não soma zero.
- **Se a rede desfizer algo definitivo, o Lastro para** e chama uma pessoa.

## Etapa 6: saída de dinheiro

O [FireFly Transaction Manager](https://github.com/hyperledger/firefly-transaction-manager) (Go, Apache 2.0) já grava os nonces antes de enviar e reenvia com o mesmo nonce. A documentação dele não descreve substituição por taxa maior, volta de confirmado para pendente nem teste com injeção de falhas. O Lastro não pretende substituí-lo: o que acrescenta é a trava no contrato, a ligação com o livro-razão e a prova sob falhas.

- **O contrato é a última trava.** Os depósitos são coletados para um `Cofre` que guarda o estado de cada pagamento. `pagar(id, ...)` e `cancelar(id)` só funcionam uma vez por id e se excluem. Errar o nonce custa gás, não dinheiro.
- **O fim vem da rede.** Só um evento `Pago` ou `Cancelado`, provado contra o cabeçalho e já definitivo, encerra o pagamento no livro. Resposta de envio nunca decide nada.
- **Gravar antes de enviar.** Reserva do saldo, nonce e transação assinada vão ao banco antes da rede. Depois de uma queda, o serviço reenvia o que está gravado.
- **Transação presa** é trocada por outra de mesmo nonce com taxa pelo menos 12,5% maior, até um teto.
- **Reorganização** devolve o pagamento para a fila de envio, com a mesma transação.
- **A trava do contrato não é enfeite.** Sem ela, a exploração achou duas falhas que fazem o sistema pagar em dobro mesmo com o controle de nonce: o nó informa um nonce adiantado e depois subestima o gás.
- **Saída que o livro não mandou para o serviço.** É sinal de que outra pessoa usa a chave do operador.
- **Falhas novas no nó hostil:** envio perdido, resposta de envio perdida, transação esquecida, nonce errado e taxa que sobe. A comparação é com um pagador ingênuo.

## Limites

- Só rede local e rede de testes. Nada de custódia nem dinheiro real.
- A prova liga os eventos ao cabeçalho, não o cabeçalho ao consenso. Um nó que inventa uma cadeia inteira engana o Lastro; contra isso, use nó próprio.
- Redes cujo recibo tem campos próprios, como as derivadas do OP Stack nos depósitos, ainda não são suportadas.

## Nome

Em 22/12/2026 não encontrei produto de pagamentos ou de blockchain chamado Lastro. No GitHub há repositórios pequenos com o nome, de outras áreas, e o usuário `lastro` já existe. Não consultei o INPI. Para um projeto aberto em `arthurhrc/lastro`, o nome serve.
