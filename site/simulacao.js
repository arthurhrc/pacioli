// A mesma regra do serviço, reduzida ao que a página mostra. Sem DOM, para testar no Node.
export const VALOR = 100;
export const FINAL = 4; // blocos por cima até um pagamento ser definitivo
export const TROCA = 3; // quantos blocos uma reorganização substitui

let serie = 0;
const hash = () => {
  serie += 1;
  return ((serie * 2654435761) >>> 0).toString(16).padStart(8, '0');
};

export function nova() {
  const s = { cadeia: [], abandonados: [], ingenua: 0, pacioli: { definitivo: 0, vistos: [], livro: [] }, lidos: 0, aviso: null };
  minerar(s, 0);
  return s;
}

const novoBloco = (s, pagos) => ({ numero: s.cadeia.length, hash: hash(), pagos });

export const naRede = (s) => s.cadeia.reduce((t, b) => t + b.pagos * VALOR, 0);
export const aConfirmar = (s) => s.pacioli.vistos.reduce((t, v) => t + v.valor, 0);

export function minerar(s, pagos = 0) {
  s.cadeia.push(novoBloco(s, pagos));
  s.aviso = null;
  acompanhar(s);
}

export function reorganizar(s, volta = false) {
  const corte = Math.max(1, s.cadeia.length - TROCA);
  const trocados = s.cadeia.slice(corte);
  if (!trocados.length) return;
  const pagos = trocados.reduce((t, b) => t + b.pagos, 0);
  s.cadeia = s.cadeia.slice(0, corte);
  s.abandonados = trocados;
  trocados.forEach((_, i) => s.cadeia.push(novoBloco(s, volta && i === trocados.length - 1 ? pagos : 0)));
  s.aviso = { pagos, volta };
  acompanhar(s);
}

function acompanhar(s) {
  // Ingênua: olha só números de bloco que ainda não viu e credita na hora.
  for (; s.lidos < s.cadeia.length; s.lidos += 1) s.ingenua += s.cadeia[s.lidos].pagos * VALOR;

  // Pacioli: estorna o que não está mais na cadeia, anota o novo e só credita com profundidade.
  const l = s.pacioli;
  const atuais = new Set(s.cadeia.map((b) => b.hash));
  const conhecidos = new Set(l.livro.map((x) => x.hash));
  for (const v of l.vistos.filter((x) => !atuais.has(x.hash))) l.livro.push({ tipo: 'estorno', valor: -v.valor, hash: v.hash, bloco: v.bloco });
  l.vistos = l.vistos.filter((x) => atuais.has(x.hash));
  for (const b of s.cadeia) {
    if (!b.pagos || conhecidos.has(b.hash)) continue;
    const v = { hash: b.hash, bloco: b.numero, valor: b.pagos * VALOR };
    l.vistos.push(v);
    l.livro.push({ tipo: 'visto', ...v });
  }
  const limite = s.cadeia.length - 1 - FINAL;
  for (const v of l.vistos.filter((x) => x.bloco <= limite)) {
    l.definitivo += v.valor;
    l.livro.push({ tipo: 'definitivo', ...v });
  }
  l.vistos = l.vistos.filter((x) => x.bloco > limite);
}
