import assert from 'node:assert/strict';
import test from 'node:test';
import { aConfirmar, FINAL, minerar, naRede, nova, reorganizar, TROCA } from './simulacao.js';

const estado = (s) => [naRede(s), s.ingenua, aConfirmar(s), s.pacioli.definitivo];

test('o pagamento some: a ingênua fica com o crédito, o Pacioli estorna', () => {
  const s = nova();
  minerar(s, 1);
  minerar(s);
  assert.deepEqual(estado(s), [100, 100, 100, 0]);
  reorganizar(s);
  assert.deepEqual(estado(s), [0, 100, 0, 0]);
  assert.deepEqual(s.pacioli.livro.map((l) => l.tipo), ['visto', 'estorno']);
});

test('o pagamento volta em outro bloco e vale uma vez', () => {
  const s = nova();
  minerar(s, 1);
  reorganizar(s, true);
  for (let i = 0; i < FINAL; i += 1) minerar(s);
  assert.deepEqual(estado(s), [100, 100, 0, 100]);
});

test('uma troca nunca alcança o que já é definitivo', () => {
  assert.ok(TROCA <= FINAL);
});

test('em qualquer sequência o Pacioli não credita além da rede', () => {
  let semente = 7;
  const sorteio = (n) => {
    semente = (semente * 48271) % 2147483647;
    return Math.floor((semente / 2147483647) * n);
  };
  let ingenuaErrou = 0;
  for (let rodada = 0; rodada < 300; rodada += 1) {
    const s = nova();
    for (let i = 0; i < 40; i += 1) {
      [() => minerar(s), () => minerar(s, 1), () => reorganizar(s), () => reorganizar(s, true)][sorteio(4)]();
      assert.ok(s.pacioli.definitivo <= naRede(s));
      assert.equal(s.pacioli.definitivo + aConfirmar(s), naRede(s));
    }
    if (s.ingenua !== naRede(s)) ingenuaErrou += 1;
  }
  assert.ok(ingenuaErrou > 0);
});
