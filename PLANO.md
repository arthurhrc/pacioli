# Lastro

Receber stablecoin sem creditar dinheiro que a rede pode desfazer.

## O problema

Uma blockchain pode trocar os últimos blocos por outros. Quando isso acontece, um pagamento que já tinha confirmações deixa de existir. Se a loja creditou na hora, ela entregou o produto e ficou sem o dinheiro.

Reproduzido em 22/12/2026 em rede local (Anvil 1.7.1, `anvil_reorg` com profundidade 4):

| | Bloco | Saldo da loja | Transferências |
|---|---|---|---|
| Antes | 7 | 100,00 | 1 |
| Depois | 7 | 0,00 | 0 |

O número do bloco é o mesmo. Quem confere só a altura não percebe nada; é preciso comparar o hash.

## A promessa

Para cada valor creditado como definitivo existe uma transferência na cadeia atual, e nenhuma transferência é creditada duas vezes. A regra vale com reorganização, nó que mente, evento repetido e processo que cai no meio.

## As peças

1. **Contratos (Solidity, Foundry).** Um endereço de depósito por pedido, calculado antes de existir (CREATE2), e a coleta para o cofre da loja. Testes de invariante: ninguém além do cofre recebe, e coletar duas vezes não muda nada.
2. **Serviço (Go, PostgreSQL).** Lê os blocos, guarda os hashes, detecta a troca e volta até o ancestral comum. O livro-razão é de partidas dobradas: crédito desfeito vira lançamento de estorno, nunca linha apagada. Estados do pagamento: visto, provável, definitivo e desfeito.
3. **Nó hostil.** Um intermediário entre o serviço e a rede que omite eventos, repete, atrasa, responde com bloco antigo e reorganiza. Usa a mesma busca da Contraprova: a menor sequência que quebra a promessa.
4. **Página.** Os blocos aparecem em tempo real e o visitante aperta "reorganizar". Um lado mostra a loja ingênua perdendo dinheiro, o outro mostra o Lastro estornando. Na versão pública, a simulação roda no navegador, sem carteira nem dinheiro.

## O que já existe

Há indexadores que tratam reorganização, como `trailofblocks/reorg-safe-indexer` e `Azzamubaidillah/reorg-safe-indexer` no GitHub. Eles entregam eventos corretos. O Lastro cuida do passo seguinte: o dinheiro creditado, o estorno contábil e a prova de que o conjunto aguenta um nó hostil.

## Ordem de construção

1. Serviço mínimo, loja ingênua e reorganização de verdade no Anvil. Pronto quando a ingênua perde dinheiro e o Lastro não.
2. Livro-razão, estados e queda no meio do processo.
3. Contratos com testes de invariante.
4. Nó hostil com busca da menor falha.
5. Página, README e artigo.

## Limites

- Só rede local e rede de testes. Nada de custódia nem dinheiro real.
- Commits com a data em que o trabalho for feito.
- Conferir se o nome Lastro está livre antes de publicar.
