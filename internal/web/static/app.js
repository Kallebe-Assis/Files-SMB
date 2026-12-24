// Comportamentos pequenos do painel (sem eval, compatível com a CSP).
(function () {
  const modal = () => document.getElementById('modal');
  const closeModal = () => { modal().innerHTML = ''; };

  function syncGuest(root) {
    const guest = root.querySelector('[data-guest-toggle]');
    const box = root.querySelector('[data-users-box]');
    if (!guest || !box) return;
    box.classList.toggle('disabled', guest.checked);
    box.querySelectorAll('input').forEach((i) => { i.disabled = guest.checked; });
  }

  function copyText(text, btn) {
    const done = () => {
      if (btn.classList.contains("copy-icon")) {
        const old = btn.title;
        btn.classList.add("done");
        btn.title = "Copiado!";
        setTimeout(() => { btn.classList.remove("done"); btn.title = old; }, 1400);
        return;
      }
      const old = btn.textContent;
      btn.textContent = "Copiado!";
      setTimeout(() => { btn.textContent = old; }, 1400);
    };
    if (navigator.clipboard && window.isSecureContext) {
      navigator.clipboard.writeText(text).then(done);
      return;
    }
    // Painel em http na LAN: a Clipboard API não funciona fora de HTTPS.
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand('copy'); done(); } finally { ta.remove(); }
  }

  document.addEventListener('click', (e) => {
    const t = e.target;
    if (t.classList.contains('modal-backdrop') || t.closest('[data-modal-close]')) {
      closeModal();
      return;
    }
    const copy = t.closest('[data-copy]');
    if (copy) { copyText(copy.dataset.copy, copy); return; }
    const reveal = t.closest('[data-toggle-password]');
    if (reveal) {
      const input = document.getElementById(reveal.dataset.togglePassword);
      const show = input.type === 'password';
      input.type = show ? 'text' : 'password';
      reveal.textContent = show ? 'Ocultar' : 'Mostrar';
    }
  });

  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && modal().innerHTML) closeModal();
  });

  document.addEventListener('change', (e) => {
    if (e.target.matches('[data-guest-toggle]')) syncGuest(e.target.closest('form'));
  });

  // Trocar o conteúdo de uma janela já aberta não repete a animação de abertura.
  document.body.addEventListener('htmx:beforeSwap', (e) => {
    if (e.detail.target.id === 'modal') e.detail.target.classList.toggle('aberto', e.detail.target.childElementCount > 0);
  });

  document.body.addEventListener('htmx:afterSwap', (e) => {
    if (e.detail.target.id !== 'modal') return;
    syncGuest(e.detail.target);
    preparaPassos(e.detail.target);
    const first = e.detail.target.querySelector('[autofocus]');
    if (first) first.focus();
  });

  // ---------- Janela de confirmação e de aviso (no lugar do confirm/alert do navegador) ----------
  let responder = null;
  function perguntar({ titulo, texto, corpo, ok, perigo, soAviso }) {
    const dlg = document.getElementById("confirm"), sim = dlg.querySelector("[data-confirm-yes]"), nao = dlg.querySelector("[data-confirm-no]");
    if (responder) responder(false);
    dlg.querySelector("h2").textContent = titulo;
    const alvo = dlg.querySelector("[data-confirm-text]");
    if (corpo) alvo.replaceChildren(corpo);
    else alvo.textContent = texto || "";
    sim.textContent = ok || "Continuar";
    sim.classList.toggle("perigo", !!perigo);
    sim.classList.toggle("segurar", !!perigo);
    if (perigo) { sim.dataset.segurar = "1200"; sim.textContent = "Segure para " + (ok || "continuar").toLowerCase(); }
    else delete sim.dataset.segurar;
    nao.hidden = !!soAviso;
    if (!dlg.open) dlg.showModal();
    (perigo ? nao : sim).focus(); // Enter sem ler não pode apagar nada
    return new Promise((r) => { responder = r; });
  }
  const avisar = (titulo, texto) => perguntar({ titulo, texto, ok: "Entendi", soAviso: true });
  function fecharPergunta(valor) {
    const r = responder;
    responder = null;
    document.getElementById("confirm").close();
    if (r) r(valor);
  }
  document.addEventListener("click", (e) => {
    if (e.target.closest("[data-confirm-yes]")) fecharPergunta(true);
    else if (e.target.closest("[data-confirm-no]") || e.target.id === "confirm") fecharPergunta(false);
  });
  document.addEventListener("segurado", (e) => { if (e.target.matches("[data-confirm-yes]")) fecharPergunta(true); });
  document.addEventListener("cancel", (e) => { // tecla Esc
    if (e.target.id === "confirm") { e.preventDefault(); fecharPergunta(false); }
  }, true);
  document.body.addEventListener("htmx:confirm", async (e) => {
    if (!e.detail.question) return; // dispara em todo pedido; só interessa quem tem hx-confirm
    e.preventDefault();
    const el = e.detail.elt, modelo = el.querySelector("template[data-confirm-body]");
    const sim = await perguntar({
      titulo: el.dataset.confirmTitle || "Confirmar?", texto: e.detail.question, corpo: modelo && modelo.content.cloneNode(true),
      ok: el.dataset.confirmOk, perigo: el.hasAttribute("data-confirm-danger"),
    });
    if (sim) e.detail.issueRequest(true);
  });

  // ---------- Horário no fuso do navegador ----------
  function localTimes(root) {
    (root || document).querySelectorAll("time[data-local]").forEach((t) => {
      const d = new Date(t.getAttribute("datetime"));
      if (isNaN(d)) return;
      const opt = t.dataset.local === "hora"
        ? { hour: "2-digit", minute: "2-digit" }
        : { day: "2-digit", month: "2-digit", year: "numeric", hour: "2-digit", minute: "2-digit" };
      t.textContent = d.toLocaleString("pt-BR", opt).replace(",", "");
      t.title = d.toLocaleString("pt-BR");
    });
    (root || document).querySelectorAll("[data-tz]").forEach((i) => { i.value = String(-new Date().getTimezoneOffset()); });
  }

  // ---------- Números que contam até o valor (data-conta: "12" ou "34%") ----------
  function contar(root) {
    if (document.hidden || matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    root.querySelectorAll("[data-conta]").forEach((el) => {
      const texto = el.textContent, m = texto.match(/^(\d+)(%?)$/);
      el.removeAttribute("data-conta"); // cada número conta uma vez só
      if (!m || m[1] === "0") return;
      const fim = Number(m[1]), t0 = performance.now(), dur = 700;
      const passo = (t) => {
        const p = Math.min(Math.max((t - t0) / dur, 0), 1);
        if (p === 1 || !el.isConnected) return;
        el.textContent = Math.round(fim * (1 - Math.pow(1 - p, 3))) + m[2];
        requestAnimationFrame(passo);
      };
      requestAnimationFrame(passo);
      setTimeout(() => { el.textContent = texto; }, dur + 20); // vale mesmo se a aba for para o fundo no meio
    });
  }

  // ---------- Botão Atualizar: recarrega a tela, com o spinner visível por pelo menos 1 s ----------
  const loading = () => document.getElementById("loading");
  const espera = (ms) => new Promise((r) => setTimeout(r, ms));
  // Busca a tela de novo. Uma conexão que caiu (rede, painel reiniciando) é tentada mais duas vezes.
  async function buscarTela() {
    for (let i = 1; ; i++) {
      const ctl = new AbortController();
      const prazo = setTimeout(() => ctl.abort(), 40000);
      try {
        const res = await fetch(location.href, { headers: { "X-QF-Refresh": "1" }, credentials: "same-origin", cache: "no-store", signal: ctl.signal });
        return { res, texto: await res.text() };
      } catch (e) {
        console.warn("Atualizar: tentativa " + i + " falhou:", e);
        if (i === 3 || ctl.signal.aborted) throw e;
        await espera(1000 * i);
      } finally {
        clearTimeout(prazo);
      }
    }
  }
  function avisoTela(texto) {
    const main = document.querySelector("main");
    main.querySelectorAll("[data-refresh-error]").forEach((n) => n.remove());
    if (!texto) return;
    const div = document.createElement("div");
    div.className = "alert error";
    div.setAttribute("role", "alert");
    div.setAttribute("data-refresh-error", "");
    div.textContent = texto;
    main.prepend(div);
  }
  async function refresh(btn) {
    const ov = loading();
    ov.classList.add("show");
    let certo = false;
    botaoAnda(btn);
    btn.disabled = true;
    try {
      const [{ res, texto }] = await Promise.all([buscarTela(), espera(1000)]);
      if (res.redirected && !res.url.startsWith(location.origin + location.pathname)) { location.href = res.url; return; }
      const novo = new DOMParser().parseFromString(texto, "text/html").querySelector("main"), atual = document.querySelector("main");
      if (!res.ok || !novo || !atual) { avisoTela("O painel respondeu com erro (" + res.status + "). Os dados abaixo são os de antes."); return; }
      atual.innerHTML = novo.innerHTML;
      if (window.htmx) window.htmx.process(atual);
      localTimes(atual);
      contar(atual);
      certo = true;
    } catch (e) {
      avisoTela(e.name === "AbortError" ? "O painel demorou demais para responder. Tente de novo." : "O painel não respondeu depois de 3 tentativas. Confira a rede ou se ele está reiniciando. Os dados abaixo são os de antes.");
    } finally {
      ov.classList.remove("show");
      btn.disabled = false;
      botaoAcaba(btn, certo);
    }
  }
  document.addEventListener("click", (e) => {
    const b = e.target.closest("[data-refresh]");
    if (b) refresh(b);
  });

  // ---------- Árvore de pastas: abre e fecha; as subpastas são buscadas no primeiro clique ----------
  document.addEventListener("click", async (e) => {
    const b = e.target.closest("[data-tree-toggle]");
    if (!b || b.disabled) return;
    const kids = b.closest("li").querySelector(":scope > ul");
    if (b.getAttribute("aria-expanded") === "true") {
      b.setAttribute("aria-expanded", "false");
      kids.hidden = true;
      return;
    }
    if (!kids.childElementCount) {
      b.disabled = true;
      try {
        const res = await fetch(b.dataset.treeToggle, { credentials: "same-origin" });
        if (res.redirected) { location.href = res.url; return; }
        if (!res.ok) throw new Error(res.status);
        kids.innerHTML = await res.text();
      } catch (err) {
        avisar("Não foi possível abrir a pasta", "Confira a conexão com o painel e tente de novo.");
        return;
      } finally {
        b.disabled = false;
      }
    }
    b.setAttribute("aria-expanded", "true");
    kids.classList.add("abrindo");
    kids.hidden = false;
  });

  // ---------- Atualização pelo painel: acompanha o andamento, inclusive enquanto o painel reinicia ----------
  let watching = false, voltou = 0;
  function trocarSeMudou(de, para, sel) {
    const a = de.querySelector(sel), b = para.querySelector(sel);
    if (a && b && a.innerHTML !== b.innerHTML) { a.innerHTML = b.innerHTML; return true; }
    return false;
  }
  function fimAtualizacao(el, conteudo) {
    const caixa = el.parentElement;
    el.replaceWith(conteudo);
    const b = caixa.querySelector(".btn");
    if (b) b.focus();
  }
  async function watchUpdate() {
    const el = document.querySelector("[data-update-watch]");
    if (!el || watching) return;
    watching = true;
    // Sem resposta do painel: ele está na última fase (reiniciar e verificar).
    const reiniciando = (t) => {
      el.querySelector("[data-update-note]").textContent = t;
      const fases = [...el.querySelectorAll("[data-update-phases] li")];
      fases.forEach((li, i) => { li.className = i === fases.length - 1 ? "now" : "ok"; });
    };
    try {
      const res = await fetch("/settings/server/status", { credentials: "same-origin" });
      if (!res.redirected && res.ok) {
        const caixa = document.createElement("div");
        caixa.innerHTML = await res.text();
        const novo = caixa.firstElementChild;
        if (!novo.hasAttribute("data-update-watch")) { fimAtualizacao(el, novo); return; } // terminou com a sessão aberta
        trocarSeMudou(el, novo, "[data-update-note]");
        trocarSeMudou(el, novo, "[data-update-phases]");
        if (trocarSeMudou(el, novo, "[data-update-log]")) { const l = el.querySelector("[data-update-log]"); l.scrollTop = l.scrollHeight; }
        voltou = 0;
        return;
      }
      if (!res.redirected) throw new Error(res.status);
      // O painel reiniciou e a sessão acabou: espera ficar estável antes de concluir.
      const h = await (await fetch("/api/v1/health")).json();
      voltou++;
      if (voltou < 5) { reiniciando("O painel voltou. Conferindo…"); return; }
      const certo = h.version === el.dataset.updateWatch;
      fimAtualizacao(el, document.getElementById(certo ? "upd-ok" : "upd-falhou").content.cloneNode(true));
    } catch (err) {
      voltou = 0;
      reiniciando("O painel está reiniciando…");
    } finally {
      watching = false;
    }
  }
  setInterval(watchUpdate, 2000);

  // ---------- Menu de três pontos ----------
  document.addEventListener("click", (e) => {
    const toggle = e.target.closest("[data-menu]");
    document.querySelectorAll(".menu.open").forEach((m) => { if (!toggle || m !== toggle.parentElement) m.classList.remove("open"); });
    if (toggle) { toggle.parentElement.classList.toggle("open"); e.stopPropagation(); }
  });

  // ---------- Modal de filtros da pesquisa (fechar sem aplicar desfaz o que foi mexido) ----------
  const campos = (dlg) => [...dlg.querySelectorAll("select, input:not([type=hidden])")];
  const setCampo = (c, v) => { c.value = v; c.dispatchEvent(new Event("change", { bubbles: true })); };
  let antes = null;
  function cancelFilters(dlg) {
    if (antes) campos(dlg).forEach((c, i) => setCampo(c, antes[i]));
    antes = null;
    if (dlg.open) dlg.close();
  }
  document.addEventListener("click", (e) => {
    const t = e.target;
    if (t.closest("[data-filters-open]")) {
      const dlg = document.querySelector("[data-filters]");
      antes = campos(dlg).map((c) => c.value);
      dlg.showModal();
    } else if (t.matches("[data-filters]") || t.closest("[data-filters-cancel]")) {
      cancelFilters(t.closest("[data-filters]"));
    } else if (t.closest("[data-filters-clear]")) {
      campos(t.closest("[data-filters]")).forEach((c) => setCampo(c, c.name === "ordem" ? "nome" : ""));
    }
  });
  document.addEventListener("cancel", (e) => { // tecla Esc
    if (e.target.matches("[data-filters]")) cancelFilters(e.target);
  }, true);
  document.addEventListener("submit", (e) => {
    const dlg = e.target.querySelector("[data-filters]");
    if (dlg && dlg.open) { antes = null; dlg.close(); }
  }, true);

  // ---------- Filtro de período da pesquisa ----------
  document.addEventListener("change", (e) => {
    if (!e.target.matches("[data-when]")) return;
    const per = e.target.value === "periodo";
    e.target.closest("form").querySelectorAll("[data-period]").forEach((l) => { l.hidden = !per; });
  });

  // ---------- Enviar arquivos e pastas ----------
  // Escolher ou arrastar só monta a lista (dlg.fila); nada é enviado antes de Confirmar.
  // Cada item da lista é { f: File, nome: caminho com subpastas, existe: já há um igual no servidor }.
  const GRANDE = 8 * 1024 * 1024; // acima disso, pergunta antes se o servidor aceita
  let envio = null; // { xhr, cancelado } enquanto há envio
  const tamanho = (b) => {
    const u = ["B", "KB", "MB", "GB", "TB"];
    let i = 0;
    while (b >= 1024 && i < u.length - 1) { b /= 1024; i++; }
    return b.toLocaleString("pt-BR", { maximumFractionDigits: i ? 1 : 0 }) + " " + u[i];
  };
  function enviarUm(url, corpo, andamento) {
    return new Promise((resolve, reject) => {
      const x = new XMLHttpRequest();
      envio.xhr = x;
      x.open("POST", url);
      x.setRequestHeader("X-CSRF-Token", JSON.parse(document.body.getAttribute("hx-headers"))["X-CSRF-Token"]);
      x.setRequestHeader("Content-Type", "application/octet-stream");
      x.upload.onprogress = (e) => andamento(e.loaded);
      x.onload = () => {
        if (!(x.getResponseHeader("Content-Type") || "").includes("json")) {
          reject(new Error(x.responseURL.includes("/login") ? "Sua sessão terminou. Entre de novo e repita o envio." : "O painel respondeu com erro (" + x.status + ")."));
          return;
        }
        resolve(JSON.parse(x.responseText));
      };
      x.onerror = () => reject(new Error("A conexão com o painel caiu. O arquivo em andamento não foi gravado."));
      x.onabort = () => reject(new Error("cancelado"));
      x.send(corpo);
    });
  }
  const parte = (dlg, n) => dlg.querySelector("[data-upload-" + n + "]");
  const MAX_LINHAS = 200; // pastas enormes: mostra o começo da lista e o total

  function alerta(dlg, texto) {
    parte(dlg, "alert").textContent = texto || "";
    parte(dlg, "alert").hidden = !texto;
  }
  function mostrarFila(dlg) {
    const fila = dlg.fila || [], tem = fila.length > 0, dups = fila.filter((x) => x.existe);
    parte(dlg, "review").hidden = !tem;
    parte(dlg, "tip").hidden = tem;
    parte(dlg, "confirm").hidden = parte(dlg, "discard").hidden = !tem;
    parte(dlg, "foot").hidden = !tem && !envio;
    parte(dlg, "dups").hidden = !dups.length;
    parte(dlg, "dups-text").textContent = dups.length === 1
      ? "“" + dups[0].nome + "” já existe nesta pasta. O que fazer?"
      : dups.length + " arquivos já existem nesta pasta. O que fazer com eles?";
    parte(dlg, "sum").textContent = (fila.length === 1 ? "1 arquivo" : fila.length.toLocaleString("pt-BR") + " arquivos") + ", " + tamanho(fila.reduce((n, x) => n + x.f.size, 0));
    const ordem = dups.concat(fila.filter((x) => !x.existe));
    const linhas = ordem.slice(0, MAX_LINHAS).map((x) => {
      const li = document.createElement("li"), nome = document.createElement("span"), tam = document.createElement("span"), tirar = document.createElement("button");
      nome.className = "upload-name";
      nome.textContent = nome.title = x.nome;
      li.append(nome);
      if (x.existe) {
        const m = document.createElement("span");
        m.className = "upload-dup";
        m.textContent = "já existe";
        li.append(m);
      }
      tam.className = "muted nowrap";
      tam.textContent = tamanho(x.f.size);
      tirar.type = "button";
      tirar.className = "link-btn";
      tirar.textContent = "Remover";
      tirar.setAttribute("aria-label", "Remover " + x.nome + " da lista");
      tirar.addEventListener("click", (e) => {
        e.stopPropagation(); // a linha some da tela antes de o clique chegar ao documento
        if (dlg.ocupado) return;
        dlg.fila = dlg.fila.filter((y) => y !== x);
        mostrarFila(dlg);
      });
      li.append(tam, tirar);
      return li;
    });
    if (ordem.length > MAX_LINHAS) {
      const li = document.createElement("li");
      li.className = "muted";
      li.textContent = "e mais " + (ordem.length - MAX_LINHAS).toLocaleString("pt-BR") + " arquivo(s)";
      linhas.push(li);
    }
    parte(dlg, "list").replaceChildren(...linhas);
  }
  function ocupar(dlg, sim) {
    dlg.ocupado = sim;
    dlg.querySelectorAll("[data-upload-pick], [data-upload-conflict], [data-upload-confirm], .upload-list button").forEach((b) => { b.disabled = sim; });
  }
  // Marca o que já existe no servidor. Devolve true se algo mudou em relação ao que estava na tela.
  async function conferir(dlg) {
    const fila = dlg.fila, url = "/files/upload/conflicts?" + new URLSearchParams({ share: dlg.dataset.share, path: dlg.dataset.path });
    const existe = new Set();
    for (let i = 0; i < fila.length; i += 1000) {
      let res;
      try {
        res = await fetch(url, {
          method: "POST", credentials: "same-origin",
          headers: { "X-CSRF-Token": JSON.parse(document.body.getAttribute("hx-headers"))["X-CSRF-Token"], "Content-Type": "application/json" },
          body: JSON.stringify({ names: fila.slice(i, i + 1000).map((x) => x.nome) }),
        });
      } catch (e) {
        throw new Error("Sem conexão com o painel. Nada foi enviado.");
      }
      if (!(res.headers.get("Content-Type") || "").includes("json")) throw new Error(res.url.includes("/login") ? "Sua sessão terminou. Entre de novo e repita o envio." : "O painel respondeu com erro (" + res.status + ").");
      const r = await res.json();
      if (r.error) throw new Error(r.error);
      r.existing.forEach((n) => existe.add(i + n));
    }
    let mudou = false;
    fila.forEach((x, i) => {
      if (!!x.existe !== existe.has(i)) mudou = true;
      x.existe = existe.has(i);
    });
    return mudou;
  }
  async function juntar(dlg, novos) {
    if (envio || dlg.ocupado) return;
    alerta(dlg, "");
    if (!novos.length) {
      alerta(dlg, "Nenhum arquivo encontrado. Pastas vazias não são enviadas.");
      return;
    }
    const chave = (x) => x.nome + "|" + x.f.size + "|" + x.f.lastModified;
    const vistos = new Set((dlg.fila || []).map(chave));
    dlg.fila = (dlg.fila || []).concat(novos.filter((x) => !vistos.has(chave(x)) && vistos.add(chave(x))));
    parte(dlg, "progress").hidden = true;
    mostrarFila(dlg);
    ocupar(dlg, true);
    try {
      await conferir(dlg);
    } catch (e) {
      alerta(dlg, e.message);
    }
    mostrarFila(dlg);
    ocupar(dlg, false);
    if (dlg.open) parte(dlg, "confirm").focus();
  }
  async function confirmar(dlg) {
    if (envio || dlg.ocupado || !dlg.fila || !dlg.fila.length) return;
    alerta(dlg, "");
    ocupar(dlg, true);
    try {
      // A pasta pode ter mudado enquanto a lista estava aberta: se mudou, a pessoa decide de novo.
      if (await conferir(dlg)) {
        mostrarFila(dlg);
        ocupar(dlg, false);
        alerta(dlg, "A pasta mudou desde a última conferência. Revise a lista e confirme de novo.");
        return;
      }
    } catch (e) {
      ocupar(dlg, false);
      alerta(dlg, e.message);
      return;
    }
    if (!dlg.open) { ocupar(dlg, false); return; } // fechou a janela durante a conferência
    const fila = dlg.fila;
    dlg.fila = [];
    envio = { xhr: null, cancelado: false };
    mostrarFila(dlg);
    await enviar(dlg, fila);
  }
  // Um pedido por arquivo, em fila.
  async function enviar(dlg, lista) {
    const status = parte(dlg, "status"), barra = parte(dlg, "bar"), erros = parte(dlg, "errors"), escolha = parte(dlg, "conflict").value;
    const total = lista.reduce((n, x) => n + x.f.size, 0), usados = new Set();
    const erro = (t) => { const li = document.createElement("li"); li.textContent = t; erros.append(li); };
    const lote = Date.now().toString(36) + Math.random().toString(36).slice(2);
    const botao = parte(dlg, "confirm");
    botao.hidden = false;
    botaoAnda(botao);
    botao.classList.add("com-parte");
    let feito = 0, ok = 0, pulados = 0, renomeados = 0, falhas = 0;
    erros.textContent = "";
    parte(dlg, "tip").hidden = true;
    parte(dlg, "progress").hidden = false;
    parte(dlg, "cancel").hidden = false;
    for (let i = 0; i < lista.length && !envio.cancelado; i++) {
      const { f, nome, existe } = lista[i];
      const mostra = (n) => {
        const b = Math.min(feito + n, total);
        barra.value = total ? b / total : i / lista.length;
        botao.textContent = Math.floor(barra.value * 100) + "%";
        botao.style.setProperty("--parte", String(Math.max(barra.value, 0.02)));
        status.textContent = "Enviando " + (i + 1) + " de " + lista.length + " (" + tamanho(b) + " de " + tamanho(total) + "): " + nome;
      };
      mostra(0);
      // A escolha só vale para os que foram mostrados como "já existe"; no resto, nunca apaga nem pula nada.
      const conflict = existe && !usados.has(nome) ? escolha : "renomear";
      usados.add(nome);
      const url = "/files/upload?" + new URLSearchParams({ share: dlg.dataset.share, path: dlg.dataset.path, name: nome, size: f.size, conflict, lote, ...(i === lista.length - 1 && { fim: 1 }) });
      try {
        let r = {};
        if (f.size > GRANDE) r = await enviarUm(url + "&check=1", null, () => {});
        if (!r.error && !r.skipped) r = await enviarUm(url, f, mostra);
        if (r.error) { falhas++; erro(nome + ": " + r.error); }
        else if (r.skipped) pulados++;
        else { ok++; if (r.name) renomeados++; }
      } catch (e) {
        if (!envio.cancelado) { falhas += lista.length - i; erro(nome + ": " + e.message); }
        break; // sem conexão ou sem sessão: os próximos falhariam igual
      }
      feito += f.size;
    }
    const partes = [ok + " enviado(s)"];
    if (renomeados) partes.push(renomeados + " com nome novo, porque já existia");
    if (pulados) partes.push(pulados + " não enviado(s), porque já existia");
    if (falhas) partes.push(falhas + " com falha");
    status.textContent = (envio.cancelado ? "Envio cancelado: " : "Concluído: ") + partes.join(", ") + ".";
    if (!envio.cancelado && !falhas) barra.value = 1;
    const cancelado = envio.cancelado;
    envio = null;
    if (ok) dlg.dataset.changed = "1";
    parte(dlg, "cancel").hidden = true;
    ocupar(dlg, false);
    parte(dlg, "conflict").selectedIndex = 0; // "Substituir" nunca fica marcado para a próxima lista
    mostrarFila(dlg);
    parte(dlg, "tip").hidden = true;
    parte(dlg, "foot").hidden = botao.hidden = false;
    botao.disabled = true;
    botaoAcaba(botao, !falhas && !cancelado);
    setTimeout(() => { botao.disabled = false; if (dlg.open && !envio) mostrarFila(dlg); }, 1500);
  }
  function abrirEnvio(dlg) {
    if (dlg.open) return;
    dlg.fila = [];
    alerta(dlg, "");
    parte(dlg, "progress").hidden = true;
    parte(dlg, "conflict").selectedIndex = 0;
    mostrarFila(dlg);
    dlg.showModal();
  }
  function fecharEnvio(dlg) {
    if (envio) return; // durante o envio, só o botão Cancelar envio
    dlg.fila = [];
    dlg.close();
    if (dlg.dataset.changed) location.reload();
  }
  document.addEventListener("click", (e) => {
    const t = e.target, dlg = document.querySelector("[data-upload]");
    if (!dlg) return;
    const pick = t.closest("[data-upload-pick]");
    if (t.closest("[data-upload-open]")) abrirEnvio(dlg);
    else if (pick) dlg.querySelector(pick.dataset.uploadPick === "folder" ? "[data-upload-folder]" : "[data-upload-files]").click();
    else if (t.closest("[data-upload-confirm]")) confirmar(dlg);
    else if (t.closest("[data-upload-cancel]") && envio) { envio.cancelado = true; if (envio.xhr) envio.xhr.abort(); }
    else if (t.closest("[data-upload-close], [data-upload-discard]")) fecharEnvio(dlg);
    else if (t === dlg && !(dlg.fila && dlg.fila.length)) fecharEnvio(dlg); // clique fora não descarta uma lista montada
  });
  document.addEventListener("change", (e) => {
    if (!e.target.matches("[data-upload-files], [data-upload-folder]")) return;
    const lista = [...e.target.files].map((f) => ({ f, nome: f.webkitRelativePath || f.name }));
    e.target.value = ""; // permite escolher os mesmos arquivos de novo
    if (lista.length) juntar(e.target.closest("[data-upload]"), lista);
  });
  document.addEventListener("cancel", (e) => { // tecla Esc
    if (e.target.matches("[data-upload]")) { e.preventDefault(); fecharEnvio(e.target); }
  }, true);

  // ---------- Arrastar arquivos do computador: só dentro de uma pasta em que a pessoa pode enviar ----------
  async function lerEntrada(ent, saida) {
    if (ent.isFile) {
      const f = await new Promise((ok, no) => ent.file(ok, no));
      saida.push({ f, nome: ent.fullPath.replace(/^\/+/, "") });
      return;
    }
    const leitor = ent.createReader();
    for (;;) { // o navegador entrega o conteúdo da pasta em blocos
      const bloco = await new Promise((ok, no) => leitor.readEntries(ok, no));
      if (!bloco.length) return;
      for (const x of bloco) await lerEntrada(x, saida);
    }
  }
  let aviso = null, avisoFim = 0;
  function avisoArrastar(texto, pode) {
    if (!aviso) {
      aviso = document.createElement("div");
      aviso.className = "drop-hint";
      aviso.append(document.createElement("p"));
    }
    aviso.firstChild.textContent = texto;
    aviso.classList.toggle("no", !pode);
    const base = document.querySelector("dialog[open]") || document.body; // um dialog aberto cobre o resto da página
    if (aviso.parentNode !== base) base.append(aviso);
    clearTimeout(avisoFim);
    avisoFim = setTimeout(() => aviso.remove(), 500); // o dragover se repete enquanto o mouse está na tela
  }
  const trazArquivos = (e) => e.dataTransfer && [...e.dataTransfer.types].includes("Files");
  const telaArquivos = () => location.pathname.startsWith("/files");
  const janelaAberta = () => { const m = document.getElementById("modal"); return !!envio || !!(m && m.childElementCount) || !!document.querySelector("dialog[open]:not([data-upload])"); };
  document.addEventListener("dragover", (e) => {
    if (!trazArquivos(e) || !telaArquivos()) return;
    e.preventDefault(); // sem isto o navegador abriria o arquivo no lugar do painel
    const dlg = document.querySelector("[data-upload]"), pode = !!dlg && !janelaAberta() && !dlg.ocupado;
    e.dataTransfer.dropEffect = pode ? "copy" : "none";
    if (pode) avisoArrastar("Solte para enviar para " + dlg.dataset.share + (dlg.dataset.path ? "/" + dlg.dataset.path : ""), true);
    else if (!dlg) avisoArrastar(location.pathname === "/files/browse" ? "Você não pode enviar arquivos para esta pasta" : "Abra uma pasta para poder enviar arquivos", false);
  });
  document.addEventListener("drop", async (e) => {
    if (!trazArquivos(e) || !telaArquivos()) return;
    e.preventDefault();
    if (aviso) aviso.remove();
    const dlg = document.querySelector("[data-upload]");
    if (!dlg || janelaAberta() || dlg.ocupado) return;
    // As entradas precisam ser lidas já: depois do primeiro await o navegador esvazia o dataTransfer.
    const entradas = [...e.dataTransfer.items].map((i) => i.webkitGetAsEntry && i.webkitGetAsEntry()).filter(Boolean);
    const soltos = [...e.dataTransfer.files];
    abrirEnvio(dlg);
    ocupar(dlg, true);
    let lista = [], falha = "";
    try {
      if (entradas.length) for (const x of entradas) await lerEntrada(x, lista);
      else lista = soltos.map((f) => ({ f, nome: f.name }));
    } catch (err) {
      falha = "Não foi possível ler tudo o que foi arrastado. Tente de novo ou use os botões acima.";
    }
    ocupar(dlg, false);
    if (!dlg.open) return;
    if (falha) alerta(dlg, falha); // lista incompleta não vai para a confirmação
    else juntar(dlg, lista);
  });
  window.addEventListener("beforeunload", (e) => { if (envio) e.preventDefault(); });

  // ---------- Segurar para confirmar: só age quando a barra enche. Soltar antes cancela ----------
  let segurando = null;
  function soltar() {
    if (!segurando) return;
    clearTimeout(segurando.fim);
    segurando.b.classList.remove("segurando");
    segurando = null;
  }
  function segurar(b) {
    if (b.disabled || segurando) return;
    if (b.form && b.type === "submit" && !b.form.reportValidity()) return;
    const ms = Number(b.dataset.segurar) || 1200;
    b.style.setProperty("--tempo", ms + "ms");
    b.classList.remove("cheio");
    b.classList.add("segurando");
    segurando = { b, fim: setTimeout(() => {
      soltar();
      b.classList.add("cheio");
      if (b.type === "submit") { b.dataset.liberado = "1"; b.form.requestSubmit(b); setTimeout(() => { delete b.dataset.liberado; b.classList.remove("cheio"); }, 0); }
      else { b.classList.remove("cheio"); b.dispatchEvent(new Event("segurado", { bubbles: true })); }
    }, ms) };
  }
  const botaoSegurar = (e) => e.target.closest && e.target.closest("[data-segurar]");
  document.addEventListener("pointerdown", (e) => { const b = botaoSegurar(e); if (b && e.button === 0) segurar(b); });
  ["pointerup", "pointercancel", "blur"].forEach((n) => window.addEventListener(n, soltar));
  document.addEventListener("pointerout", (e) => { if (segurando && e.target === segurando.b && !segurando.b.contains(e.relatedTarget)) soltar(); });
  document.addEventListener("contextmenu", (e) => { if (botaoSegurar(e)) e.preventDefault(); });
  document.addEventListener("keydown", (e) => {
    const b = botaoSegurar(e);
    if (!b || (e.key !== " " && e.key !== "Enter")) return;
    e.preventDefault();
    if (!e.repeat) segurar(b);
  });
  document.addEventListener("keyup", (e) => { if (botaoSegurar(e)) { e.preventDefault(); soltar(); } });
  document.addEventListener("click", (e) => { const b = botaoSegurar(e); if (b && !b.dataset.liberado) { e.preventDefault(); e.stopImmediatePropagation(); } }, true);
  document.addEventListener("submit", (e) => { // Enter num campo não pula a confirmação
    const b = e.target.querySelector("button[type=submit][data-segurar]");
    if (b && !b.dataset.liberado) { e.preventDefault(); e.stopImmediatePropagation(); }
  }, true);

  // ---------- O próprio botão mostra o andamento e termina em sucesso ou erro ----------
  function botaoAnda(b) {
    if (!b || !b.classList.contains("btn") || b.classList.contains("icon-only") || b.dataset.texto) return;
    b.dataset.texto = b.innerHTML;
    b.style.minWidth = b.offsetWidth + "px";
    b.classList.add("andando");
  }
  function botaoAcaba(b, certo) {
    if (!b || !b.dataset.texto) return;
    b.classList.remove("andando", "com-parte");
    b.style.removeProperty("--parte");
    b.classList.add(certo ? "feito" : "falhou");
    b.textContent = certo ? "Pronto" : "Não deu certo";
    setTimeout(() => {
      if (!b.dataset.texto) return;
      b.innerHTML = b.dataset.texto;
      delete b.dataset.texto;
      b.classList.remove("feito", "falhou");
      b.style.minWidth = "";
    }, 1500);
  }
  const botaoDo = (d) => (d.elt.matches("form") ? d.elt.querySelector("button[type=submit]") : d.elt.matches("button") ? d.elt : null);
  document.body.addEventListener("htmx:beforeRequest", (e) => {
    const b = botaoDo(e.detail);
    if (b && (b.type === "submit" || b.dataset.mostra !== undefined)) botaoAnda(b);
  });
  document.body.addEventListener("htmx:afterRequest", (e) => { const b = botaoDo(e.detail); if (b && b.isConnected) botaoAcaba(b, e.detail.successful); });
  document.addEventListener("submit", (e) => { if (!e.defaultPrevented && !e.target.matches("[hx-post], [hx-get]")) botaoAnda(e.target.querySelector("button[type=submit]")); });
  window.addEventListener("pageshow", (e) => { if (e.persisted) location.reload(); }); // voltar no navegador: sem botão preso

  // ---------- Pesquisa que abre pelo ícone ----------
  document.addEventListener("click", (e) => {
    const b = e.target.closest("[data-busca-abre]");
    if (!b) return;
    const f = b.closest("form"), campo = f.querySelector("input[type=search]");
    if (!f.classList.contains("aberta")) { f.classList.add("aberta"); b.setAttribute("aria-expanded", "true"); campo.focus(); }
    else if (campo.value.trim()) f.requestSubmit();
    else { f.classList.remove("aberta"); b.setAttribute("aria-expanded", "false"); }
  });
  document.addEventListener("focusout", (e) => {
    const f = e.target.matches("[data-busca] input[type=search]") && e.target.form;
    if (!f || e.target.value.trim() || f.contains(e.relatedTarget)) return;
    f.classList.remove("aberta");
    f.querySelector("[data-busca-abre]").setAttribute("aria-expanded", "false");
  });
  document.addEventListener("keydown", (e) => { if (e.key === "Escape" && e.target.matches("[data-busca] input[type=search]")) { e.target.value = ""; e.target.blur(); } });

  // ---------- Remover o Files-SMB: uma etapa por vez ----------
  function passo(form, n) {
    const total = form.querySelectorAll("[data-passo]").length;
    n = Math.min(Math.max(n, 1), total);
    form.dataset.passos = n;
    form.querySelectorAll("[data-passo]").forEach((s) => { s.hidden = Number(s.dataset.passo) !== n; });
    form.querySelectorAll(".trilha li").forEach((li, i) => { li.className = i + 1 < n ? "feita" : i + 1 === n ? "agora" : ""; });
    form.querySelector("[data-passo-volta]").hidden = n === 1;
    const vai = form.querySelector("[data-passo-vai]");
    vai.hidden = n === total;
    vai.textContent = n === 1 ? "Continuar sem outro backup" : "Continuar";
  }
  function preparaPassos(raiz) { const f = raiz.querySelector("form[data-passos]"); if (f) passo(f, Number(f.dataset.passos)); }
  function avancaPasso(form) {
    const n = Number(form.dataset.passos), sec = form.querySelector('[data-passo="' + n + '"]'), frase = sec.querySelector("[data-frase]");
    if (frase) {
      const pedida = form.querySelector('[name="mode"]:checked').value === "arquivos" ? "APAGAR ARQUIVOS" : "DESINSTALAR";
      frase.setCustomValidity(frase.value.trim() === pedida ? "" : "Digite exatamente: " + pedida);
    }
    if ([...sec.querySelectorAll("input")].every((i) => i.reportValidity())) passo(form, n + 1);
  }
  document.addEventListener("click", (e) => {
    const vai = e.target.closest("[data-passo-vai]"), volta = e.target.closest("[data-passo-volta]");
    if (vai) avancaPasso(vai.form);
    else if (volta) passo(volta.form, Number(volta.form.dataset.passos) - 1);
  });
  document.addEventListener("input", (e) => { if (e.target.matches("[data-frase]")) e.target.setCustomValidity(""); });
  document.addEventListener("keydown", (e) => {
    const f = e.key === "Enter" && e.target.matches("form[data-passos] input") && e.target.form;
    if (f) { e.preventDefault(); avancaPasso(f); }
  });
  // Acompanha a remoção. Quando o painel deixa de responder, ela terminou.
  let semResposta = 0;
  setInterval(async () => {
    const el = document.querySelector("[data-remove-watch]");
    if (!el) return;
    try {
      const res = await fetch("/settings/server/remove/status", { credentials: "same-origin" });
      if (res.redirected || !res.ok) throw new Error(res.status);
      semResposta = 0;
      const caixa = document.createElement("div");
      caixa.innerHTML = await res.text();
      el.replaceWith(caixa.firstElementChild);
    } catch (err) {
      const fim = document.getElementById("removido");
      if (++semResposta >= 3 && fim) el.replaceWith(fim.content.cloneNode(true));
    }
  }, 2000);

  // ---------- Atualização em andamento: avisa todas as telas e segura as ações ----------
  const faixa = document.getElementById("manutencao");
  let travado = false, caiu = false;
  const textoFaixa = (t) => { const s = faixa.querySelector("[data-manut-texto]"); if (s.textContent !== t) s.textContent = t; };
  async function verAviso() {
    if (!faixa) return;
    try {
      const a = await (await fetch("/api/v1/aviso", { cache: "no-store" })).json();
      if (a.atualizando) {
        travado = true;
        textoFaixa("O painel está sendo atualizado. Termine de ler com calma: as alterações voltam em instantes, e as pastas de rede continuam funcionando.");
      } else if (travado && (caiu || a.versao !== faixa.dataset.versao)) {
        textoFaixa(a.versao !== faixa.dataset.versao ? "O painel foi atualizado para a versão " + a.versao + "." : "O painel voltou.");
        faixa.querySelector(".spinner").hidden = true;
        faixa.querySelector("[data-manut-recarregar]").hidden = false;
        faixa.hidden = false;
        return; // fica até a pessoa entrar de novo
      } else travado = false;
    } catch (err) {
      if (travado) { caiu = true; textoFaixa("O painel está reiniciando. Volta em alguns segundos."); }
    }
    faixa.hidden = !travado;
    document.body.classList.toggle("travado", travado);
  }
  (async () => {
    for (;;) {
      if (!document.hidden || envio) await verAviso();
      await espera(travado ? 2000 : 10000);
    }
  })();
  document.addEventListener("visibilitychange", () => { if (!document.hidden) verAviso(); });
  document.addEventListener("click", (e) => { if (e.target.closest("[data-manut-recarregar]")) location.reload(); });
  document.addEventListener("submit", (e) => {
    if (!travado || e.target.method === "get" && !e.target.hasAttribute("hx-post") || e.target.getAttribute("hx-post") === "/logout") return;
    e.preventDefault();
    e.stopImmediatePropagation();
    avisar("Painel em atualização", "As alterações estão pausadas por alguns instantes. O que você digitou continua aqui.");
  }, true);

  // ---------- Ajuda: contador, anexos e conversa ----------
  async function contarChamados() {
    const b = document.querySelector("[data-ajuda-flutua]");
    if (!b || document.hidden) return;
    try {
      const res = await fetch("/ajuda/contador", { credentials: "same-origin" });
      if (res.redirected || !res.ok) return;
      const { n } = await res.json(), c = b.querySelector(".contagem");
      c.hidden = !n;
      c.textContent = n;
      b.setAttribute("aria-label", n ? "Ajuda e suporte: " + n + " aguardando você" : "Ajuda e suporte");
    } catch (err) { /* sem suporte, o botão só fica sem número */ }
  }
  contarChamados();
  document.addEventListener("change", (e) => {
    const cx = e.target.type === "file" && e.target.closest("[data-anexos]");
    if (!cx) return;
    const fs = [...e.target.files], grande = fs.find((f) => f.size > 10 * 1024 * 1024);
    if (fs.length > 5 || grande) {
      e.target.value = "";
      avisar("Anexo não aceito", grande ? "“" + grande.name + "” passa de 10 MB." : "Escolha até 5 arquivos por mensagem.");
    }
    cx.querySelector("[data-anexos-lista]").textContent = e.target.files.length ? [...e.target.files].map((f) => f.name + " (" + tamanho(f.size) + ")").join(", ") : "Até 5 arquivos de 10 MB";
  });
  const conversa = document.querySelector("[data-conversa]");
  if (conversa) {
    conversa.scrollTop = conversa.scrollHeight;
    setInterval(async () => { // só com a tela aberta e em uso
      if (document.hidden || !document.hasFocus()) return;
      try {
        const res = await fetch("/ajuda/mensagens?id=" + encodeURIComponent(conversa.dataset.conversa), { credentials: "same-origin" });
        if (res.redirected || res.status !== 200) return;
        const cx = document.createElement("div");
        cx.innerHTML = await res.text();
        if (cx.childElementCount <= conversa.childElementCount) return;
        const noFim = conversa.scrollHeight - conversa.scrollTop - conversa.clientHeight < 60;
        conversa.append(...[...cx.children].slice(conversa.childElementCount));
        localTimes(conversa);
        if (noFim) conversa.scrollTop = conversa.scrollHeight;
      } catch (err) { /* tenta de novo na próxima */ }
    }, 30000);
  }

  const pronto = () => { localTimes(document); contar(document); };
  document.addEventListener("DOMContentLoaded", pronto);
  if (document.readyState !== "loading") pronto();
  document.body.addEventListener("htmx:afterSettle", pronto);

  // Erros de rede/servidor viram aviso em vez de clique "sem efeito".
  document.body.addEventListener('htmx:responseError', (e) => {
    avisar('O painel não concluiu o pedido', (e.detail.xhr.responseText || 'Tente de novo em instantes.').slice(0, 600));
  });
  document.body.addEventListener('htmx:sendError', () => {
    avisar('Sem conexão com o painel', 'Confira a rede ou se o painel está reiniciando e tente de novo.');
  });
})();
