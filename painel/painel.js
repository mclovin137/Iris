"use strict";
// Em outro endereço (Cloudflare), config.js define window.IRIS_URL. No próprio binário, usa a mesma origem.
const base = window.IRIS_URL || "";
const el = (id) => document.getElementById(id);
const guardada = {
  ler() { try { return sessionStorage.getItem("iris-chave") || ""; } catch { return ""; } },
  gravar(v) { try { v ? sessionStorage.setItem("iris-chave", v) : sessionStorage.removeItem("iris-chave"); } catch { /* segue só em memória */ } },
};
let chave = guardada.ler();

const numero = new Intl.NumberFormat("pt-BR");
const dolar = new Intl.NumberFormat("pt-BR", { style: "currency", currency: "USD", maximumFractionDigits: 4 });
const tempo = (ms) => ms == null ? "–" : ms >= 1000 ? `${numero.format(Math.round(ms / 100) / 10)} s` : `${Math.round(ms)} ms`;
const pct = (v) => `${Math.round(v * 100)}%`;

class SemAcesso extends Error {}

async function ler(caminho) {
  const r = await fetch(base + caminho, { headers: { Authorization: `Bearer ${chave}` } });
  if (r.status === 401 || r.status === 403) throw new SemAcesso();
  if (!r.ok) throw new Error(`A Íris respondeu ${r.status}.`);
  return r.json();
}

// Tudo entra como texto; nada da API vira HTML.
function linha(...celulas) {
  const tr = document.createElement("tr");
  for (const c of celulas) {
    const td = document.createElement("td");
    if (c instanceof Node) td.append(c); else td.textContent = c;
    if (/^[\d–]/.test(td.textContent)) td.className = "num";
    tr.append(td);
  }
  return tr;
}

function preencher(id, linhas, vazio) {
  if (!linhas.length) {
    const td = document.createElement("td");
    td.colSpan = 9;
    td.textContent = vazio;
    const tr = document.createElement("tr");
    tr.append(td);
    linhas = [tr];
  }
  el(id).replaceChildren(...linhas);
}

function situacao(texto, tipo) {
  const s = document.createElement("span");
  s.className = `status status--${tipo}`;
  s.textContent = texto;
  return s;
}

function veredito(v) {
  const d = document.createElement("div");
  d.className = "cartao";
  const t = document.createElement("h3");
  t.className = "cartao__titulo";
  t.textContent = v.perfil;
  const p = document.createElement("p");
  p.className = "cartao__texto";
  p.textContent = {
    decidido: `${v.melhor} é o melhor avaliado.`,
    empate: "Empate: a diferença cabe na margem de erro.",
    amostra_insuficiente: "Ainda não dá para dizer. São precisas 30 avaliações em cada um de pelo menos dois modelos.",
  }[v.situacao];
  const n = document.createElement("p");
  n.className = "painel__suave";
  n.textContent = `${numero.format(v.avaliacoes)} avaliações no período`
    + (v.sem_amostra && v.situacao !== "amostra_insuficiente" ? `. Fora da comparação por falta de amostra: ${v.sem_amostra.join(", ")}` : "");
  d.append(t, p, n);
  return d;
}

function modelo(m) {
  if (!m.tem_chave) return situacao("Sem chave no servidor", "erro");
  if (m.nome_existe === false) return situacao("O provedor não oferece mais", "erro");
  if (m.situacao === "em_pausa") return situacao(`Cota esgotada até ${new Date(m.pausa_ate).toLocaleTimeString("pt-BR")}`, "aviso");
  if (m.situacao === "aberto") return situacao("Fora da rota por falhas", "erro");
  if (m.situacao === "meio_aberto") return situacao("Testando de novo", "aviso");
  return situacao("Disponível", "sucesso");
}

function mostrar(uso, saude, perfis) {
  el("versao").textContent = `Configuração ${perfis.versao}`;
  el("aviso").hidden = !perfis.ultima_recusa;
  el("aviso").textContent = perfis.ultima_recusa ? `O último arquivo foi recusado e o anterior continua valendo: ${perfis.ultima_recusa}` : "";
  const v = uso.vereditos.map(veredito);
  if (!v.length) v.push(Object.assign(document.createElement("p"), { textContent: "Nenhum pedido no período." }));
  el("vereditos").replaceChildren(...v);
  preencher("uso", uso.uso.map((u) => linha(
    u.perfil, u.modelo || "reserva ou cache", numero.format(u.pedidos),
    u.pedidos > u.cancelados ? pct(u.sucessos / (u.pedidos - u.cancelados)) : "–",
    tempo(u.primeiro_token_p95_ms), tempo(u.p95_ms), numero.format(u.tokens_entrada + u.tokens_saida),
    u.custo_usd == null ? "–" : dolar.format(u.custo_usd) + (u.pedidos_sem_custo ? ` (${numero.format(u.pedidos_sem_custo)} sem preço)` : ""),
    u.aprovacao ? `${pct(u.aprovacao.valor)} de ${numero.format(u.avaliacoes)} (${pct(u.aprovacao.minimo)} a ${pct(u.aprovacao.maximo)})` : "–",
  )), "Nenhum pedido no período.");
  preencher("modelos", saude.modelos.map((m) => linha(m.id, m.provedor, modelo(m), m.local ? "Rede interna" : "Externo")), "Nenhum modelo.");
  const filas = Object.entries(saude.filas).sort().map(([n, f]) => linha(n.replace(":", " "), String(f.em_uso), String(f.esperando)));
  if (saude.jobs) filas.push(linha("jobs", String(saude.jobs.executando), String(saude.jobs.fila)));
  preencher("filas", filas, "Nenhuma fila usada desde que a Íris subiu.");
}

function erro(texto) {
  el("erro-chave").textContent = texto;
  el("campo-chave").dataset.estado = texto ? "erro" : "";
  el("chave").setAttribute("aria-invalid", String(Boolean(texto)));
}

function sair(motivo = "") {
  chave = "";
  guardada.gravar("");
  el("conteudo").hidden = el("filtro").hidden = true;
  el("entrada").hidden = false;
  el("versao").textContent = "";
  erro(motivo);
}

async function atualizar() {
  try {
    const dados = await Promise.all([ler(`/api/v1/operacao/uso?dias=${el("dias").value}`), ler("/api/v1/operacao/saude"), ler("/api/v1/operacao/perfis")]);
    guardada.gravar(chave);
    el("entrada").hidden = true;
    el("conteudo").hidden = el("filtro").hidden = false;
    mostrar(...dados);
  } catch (e) {
    if (e instanceof SemAcesso) { sair("A chave não vale ou não é do tipo operação. Confira e tente de novo."); return; }
    const texto = `Não foi possível falar com a Íris. ${e.message} Confira a conexão e atualize.`;
    if (el("conteudo").hidden) { erro(texto); return; }
    el("aviso").hidden = false;
    el("aviso").textContent = texto;
  }
}

el("entrada").addEventListener("submit", (e) => { e.preventDefault(); erro(""); chave = el("chave").value.trim(); el("chave").value = ""; atualizar(); });
el("filtro").addEventListener("submit", (e) => { e.preventDefault(); atualizar(); });
el("dias").addEventListener("change", atualizar);
el("sair").addEventListener("click", () => sair());
if (chave) atualizar();
