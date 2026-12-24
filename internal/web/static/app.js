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
    const first = e.detail.target.querySelector('[autofocus]');
    if (first) first.focus();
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
    } catch (e) {
      avisoTela(e.name === "AbortError" ? "O painel demorou demais para responder. Tente de novo." : "O painel não respondeu depois de 3 tentativas. Confira a rede ou se ele está reiniciando. Os dados abaixo são os de antes.");
    } finally {
      ov.classList.remove("show");
      btn.disabled = false;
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
        alert("Não foi possível abrir a pasta.");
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
  async function watchUpdate() {
    const el = document.querySelector("[data-update-watch]");
    if (!el || watching) return;
    watching = true;
    const aviso = (t) => { const n = el.querySelector("[data-update-note]"); if (n) n.textContent = t; };
    try {
      const res = await fetch("/settings/server/status", { credentials: "same-origin" });
      if (!res.redirected && res.ok) {
        const pre = el.querySelector("details");
        const aberto = pre && pre.open;
        el.outerHTML = await res.text();
        if (!document.querySelector("[data-update-watch]")) { location.reload(); return; } // terminou sem reiniciar o painel
        const novo = document.querySelector("[data-update] details");
        if (novo && aberto) novo.open = true;
        voltou = 0;
        return;
      }
      if (!res.redirected) throw new Error(res.status);
      // O painel reiniciou e a sessão acabou: espera ficar estável antes de concluir.
      const h = await (await fetch("/api/v1/health")).json();
      voltou++;
      if (voltou < 5) { aviso("O painel voltou. Conferindo…"); return; }
      const certo = h.version === el.dataset.updateWatch;
      el.removeAttribute("data-update-watch");
      el.innerHTML = "<h3></h3><p class=\"muted\"></p><a class=\"btn primary\" href=\"/login\">Entrar de novo</a>";
      el.querySelector("h3").textContent = certo ? "Files-SMB atualizado para a versão " + h.version : "A atualização não foi concluída";
      el.querySelector("p").textContent = certo ? "O painel reiniciou, por isso é preciso entrar de novo." : "A versão " + h.version + " continua instalada. Entre de novo para ver o registro nesta aba.";
    } catch (err) {
      voltou = 0;
      aviso("O painel está reiniciando…");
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
        status.textContent = "Enviando " + (i + 1) + " de " + lista.length + " (" + tamanho(b) + " de " + tamanho(total) + "): " + nome;
      };
      mostra(0);
      // A escolha só vale para os que foram mostrados como "já existe"; no resto, nunca apaga nem pula nada.
      const conflict = existe && !usados.has(nome) ? escolha : "renomear";
      usados.add(nome);
      const url = "/files/upload?" + new URLSearchParams({ share: dlg.dataset.share, path: dlg.dataset.path, name: nome, size: f.size, conflict });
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
    envio = null;
    if (ok) dlg.dataset.changed = "1";
    parte(dlg, "cancel").hidden = true;
    ocupar(dlg, false);
    parte(dlg, "conflict").selectedIndex = 0; // "Substituir" nunca fica marcado para a próxima lista
    mostrarFila(dlg);
    parte(dlg, "tip").hidden = true;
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

  const pronto = () => { localTimes(document); contar(document); };
  document.addEventListener("DOMContentLoaded", pronto);
  if (document.readyState !== "loading") pronto();
  document.body.addEventListener("htmx:afterSettle", pronto);

  // Erros de rede/servidor viram aviso em vez de clique "sem efeito".
  document.body.addEventListener('htmx:responseError', (e) => {
    alert('Erro ' + e.detail.xhr.status + ': ' + (e.detail.xhr.responseText || 'falha na requisição'));
  });
  document.body.addEventListener('htmx:sendError', () => {
    alert('Sem conexão com o painel.');
  });
})();
