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

  // ---------- Enviar arquivos e pastas: um pedido por arquivo, em fila ----------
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
  async function enviar(dlg, lista) {
    if (!lista.length || envio) return;
    const q = (n) => dlg.querySelector("[data-upload-" + n + "]");
    const status = q("status"), barra = q("bar"), erros = q("errors");
    const total = lista.reduce((n, f) => n + f.size, 0);
    const erro = (t) => { const li = document.createElement("li"); li.textContent = t; erros.append(li); };
    let feito = 0, ok = 0, pulados = 0, renomeados = 0, falhas = 0;
    envio = { xhr: null, cancelado: false };
    erros.textContent = "";
    q("progress").hidden = false;
    q("cancel").hidden = false;
    dlg.querySelectorAll("[data-upload-pick], [data-upload-conflict]").forEach((b) => { b.disabled = true; });
    for (let i = 0; i < lista.length && !envio.cancelado; i++) {
      const f = lista[i], nome = f.webkitRelativePath || f.name;
      const mostra = (n) => {
        const b = Math.min(feito + n, total);
        barra.value = total ? b / total : i / lista.length;
        status.textContent = "Enviando " + (i + 1) + " de " + lista.length + " (" + tamanho(b) + " de " + tamanho(total) + "): " + nome;
      };
      mostra(0);
      const url = "/files/upload?" + new URLSearchParams({ share: dlg.dataset.share, path: dlg.dataset.path, name: nome, size: f.size, conflict: q("conflict").value });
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
    if (pulados) partes.push(pulados + " pulado(s), porque já existia");
    if (falhas) partes.push(falhas + " não enviado(s)");
    status.textContent = (envio.cancelado ? "Envio cancelado: " : "Concluído: ") + partes.join(", ") + ".";
    if (!envio.cancelado && !falhas) barra.value = 1;
    envio = null;
    if (ok) dlg.dataset.changed = "1";
    q("cancel").hidden = true;
    dlg.querySelectorAll("[data-upload-pick], [data-upload-conflict]").forEach((b) => { b.disabled = false; });
  }
  function fecharEnvio(dlg) {
    if (envio) return; // durante o envio, só o botão Cancelar envio
    dlg.close();
    if (dlg.dataset.changed) location.reload();
  }
  document.addEventListener("click", (e) => {
    const t = e.target, dlg = document.querySelector("[data-upload]");
    if (!dlg) return;
    const pick = t.closest("[data-upload-pick]");
    if (t.closest("[data-upload-open]")) dlg.showModal();
    else if (pick) dlg.querySelector(pick.dataset.uploadPick === "folder" ? "[data-upload-folder]" : "[data-upload-files]").click();
    else if (t.closest("[data-upload-cancel]") && envio) { envio.cancelado = true; if (envio.xhr) envio.xhr.abort(); }
    else if (t.closest("[data-upload-close]") || t === dlg) fecharEnvio(dlg);
  });
  document.addEventListener("change", (e) => {
    if (!e.target.matches("[data-upload-files], [data-upload-folder]")) return;
    const lista = [...e.target.files];
    e.target.value = ""; // permite escolher os mesmos arquivos de novo
    enviar(e.target.closest("[data-upload]"), lista);
  });
  document.addEventListener("cancel", (e) => { // tecla Esc
    if (e.target.matches("[data-upload]")) { e.preventDefault(); fecharEnvio(e.target); }
  }, true);
  window.addEventListener("beforeunload", (e) => { if (envio) e.preventDefault(); });

  document.addEventListener("DOMContentLoaded", () => localTimes(document));
  if (document.readyState !== "loading") localTimes(document);
  document.body.addEventListener("htmx:afterSettle", (e) => localTimes(document));

  // Erros de rede/servidor viram aviso em vez de clique "sem efeito".
  document.body.addEventListener('htmx:responseError', (e) => {
    alert('Erro ' + e.detail.xhr.status + ': ' + (e.detail.xhr.responseText || 'falha na requisição'));
  });
  document.body.addEventListener('htmx:sendError', () => {
    alert('Sem conexão com o painel.');
  });
})();
