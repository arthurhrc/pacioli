import { aConfirmar, FINAL, minerar, naRede, nova, reorganizar, VALOR } from './simulacao.js';

const $ = (id) => document.getElementById(id);
const VISIVEIS = 8;
let s;

function el(tag, classe = '', texto = '') {
  const e = document.createElement(tag);
  if (classe) e.className = classe;
  if (texto !== '') e.textContent = texto;
  return e;
}

function bloco(b, classe) {
  const li = el('li', classe);
  li.append(el('span', 'numero', `#${b.numero}`), el('span', 'hash', b.hash.slice(0, 4)));
  if (b.pagos) li.append(el('span', 'moeda', String(b.pagos * VALOR)));
  return li;
}

function desenharRede() {
  const inicio = Math.max(0, s.cadeia.length - VISIVEIS);
  const ultimo = s.cadeia.length - 1;
  $('cadeia').replaceChildren(...s.cadeia.slice(inicio).map((b) => bloco(b, ultimo - b.numero >= FINAL ? 'firme' : '')));
  // Os abandonados ficam sob os números que ocupavam.
  $('abandonados').replaceChildren(...s.cadeia.slice(inicio).map((b) => {
    const velho = s.abandonados.find((x) => x.numero === b.numero);
    return velho ? bloco(velho, '') : el('li', 'vazio');
  }));
}

function pilha(rotulo, moedas, pendentes = 0) {
  const p = el('div', 'prato');
  const altura = el('div', 'moedas');
  const cheias = moedas / VALOR;
  const vazias = pendentes / VALOR;
  for (let i = 0; i < Math.min(6, vazias); i += 1) altura.append(el('i', 'pendente'));
  for (let i = 0; i < Math.min(6, cheias); i += 1) altura.append(el('i'));
  p.append(altura, el('strong', '', String(moedas)), el('span', '', rotulo));
  return p;
}

function balanca(id, creditado, pendente, texto) {
  const caixa = $(id).querySelector('.balanca');
  const rede = naRede(s);
  const falta = creditado - rede;
  caixa.classList.toggle('pende', falta > 0);
  caixa.replaceChildren(pilha('creditado', creditado, pendente), pilha('na rede', rede));
  const v = $(id).querySelector('.veredito');
  v.classList.toggle('ruim', falta > 0);
  v.textContent = falta > 0 ? `${falta} creditados sem dinheiro na rede.` : texto;
}

function desenharLivro() {
  const nomes = { visto: 'Visto, a confirmar', estorno: 'Estorno', definitivo: 'Definitivo' };
  const linhas = s.pacioli.livro.slice(-8).reverse().map((l) => {
    const tr = el('tr', l.tipo);
    tr.append(el('td', '', nomes[l.tipo]), el('td', '', `#${l.bloco}`), el('td', 'hash', l.hash.slice(0, 4)), el('td', 'valor', String(l.valor)));
    return tr;
  });
  if (!linhas.length) {
    const tr = el('tr');
    const td = el('td', '', 'Nenhum pagamento ainda.');
    td.colSpan = 4;
    tr.append(td);
    linhas.push(tr);
  }
  $('livro').replaceChildren(...linhas);
}

function aviso() {
  if (!s.aviso) return aConfirmar(s) ? 'Há um pagamento recente na rede. Reorganize agora para ver o que acontece.' : 'Faça um pagamento para começar.';
  if (!s.aviso.pagos) return 'Os últimos blocos mudaram, mas nenhum pagamento estava neles. Repare que os números são os mesmos e os hashes não.';
  return s.aviso.volta ? 'O pagamento saiu do bloco antigo e entrou em outro.' : 'O pagamento sumiu. Os números dos blocos são os mesmos, só os hashes mudaram.';
}

function desenhar() {
  desenharRede();
  const espera = aConfirmar(s);
  balanca('ingenua', s.ingenua, 0, 'As contas batem.');
  balanca('pacioli', s.pacioli.definitivo, espera, espera ? `${espera} esperando a rede firmar.` : 'As contas batem.');
  desenharLivro();
  $('aviso').textContent = aviso();
}

function recomecar() {
  s = nova();
  minerar(s);
  minerar(s);
  minerar(s, 1);
  minerar(s);
}

const agir = (id, f) => $(id).addEventListener('click', () => { f(); desenhar(); });
agir('pagar', () => minerar(s, 1));
agir('minerar', () => minerar(s));
agir('reorganizar', () => reorganizar(s, $('volta').checked));
agir('recomecar', recomecar);
recomecar();
desenhar();
