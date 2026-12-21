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
  async function refresh(btn) {
    const ov = loading();
    ov.classList.add("show");
    btn.disabled = true;
    const minimo = new Promise((r) => setTimeout(r, 1000));
    try {
      const [res] = await Promise.all([fetch(location.href, { headers: { "X-QF-Refresh": "1" }, credentials: "same-origin" }), minimo]);
      if (res.redirected && !res.url.startsWith(location.origin + location.pathname)) { location.href = res.url; return; }
      const doc = new DOMParser().parseFromString(await res.text(), "text/html");
      const novo = doc.querySelector("main"), atual = document.querySelector("main");
      if (!novo || !atual) { location.reload(); return; }
      atual.innerHTML = novo.innerHTML;
      if (window.htmx) window.htmx.process(atual);
      localTimes(atual);
    } catch (e) {
      alert("Sem conexão com o painel.");
    } finally {
      ov.classList.remove("show");
      btn.disabled = false;
    }
  }
  document.addEventListener("click", (e) => {
    const b = e.target.closest("[data-refresh]");
    if (b) refresh(b);
  });

  // ---------- Menu de três pontos ----------
  document.addEventListener("click", (e) => {
    const toggle = e.target.closest("[data-menu]");
    document.querySelectorAll(".menu.open").forEach((m) => { if (!toggle || m !== toggle.parentElement) m.classList.remove("open"); });
    if (toggle) { toggle.parentElement.classList.toggle("open"); e.stopPropagation(); }
  });

  // ---------- Filtro de período da pesquisa ----------
  document.addEventListener("change", (e) => {
    if (!e.target.matches("[data-when]")) return;
    const per = e.target.value === "periodo";
    e.target.closest("form").querySelectorAll("[data-period]").forEach((l) => { l.hidden = !per; });
  });

  document.addEventListener("DOMContentLoaded", () => localTimes(document));
  if (document.readyState !== "loading") localTimes(document);
  document.body.addEventListener("htmx:afterSettle", (e) => localTimes(e.detail.elt || document));

  // Erros de rede/servidor viram aviso em vez de clique "sem efeito".
  document.body.addEventListener('htmx:responseError', (e) => {
    alert('Erro ' + e.detail.xhr.status + ': ' + (e.detail.xhr.responseText || 'falha na requisição'));
  });
  document.body.addEventListener('htmx:sendError', () => {
    alert('Sem conexão com o painel.');
  });
})();
