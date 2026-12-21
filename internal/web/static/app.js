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
      const old = btn.textContent;
      btn.textContent = 'Copiado!';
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

  // Erros de rede/servidor viram aviso em vez de clique "sem efeito".
  document.body.addEventListener('htmx:responseError', (e) => {
    alert('Erro ' + e.detail.xhr.status + ': ' + (e.detail.xhr.responseText || 'falha na requisição'));
  });
  document.body.addEventListener('htmx:sendError', () => {
    alert('Sem conexão com o painel.');
  });
})();
