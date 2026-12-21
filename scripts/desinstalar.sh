#!/bin/bash
# Remove o QuasarFiles (o painel). O Samba e os arquivos compartilhados NUNCA são apagados.
#
#   bash /opt/quasarfiles/desinstalar.sh             com terminal: pergunta o modo; sem terminal (Central): --simples
#   bash /opt/quasarfiles/desinstalar.sh --simples   remove o painel; mantém administrador, configuração e cópias
#   bash /opt/quasarfiles/desinstalar.sh --completa  remove também os dados do painel (admin, configuração, cópias)
#
# Em qualquer modo continuam no servidor: o pacote samba, o smb.conf, os compartilhamentos e seus arquivos,
# os usuários do Samba e as cópias do smb.conf em /etc/samba/backups. O Samba segue servindo normalmente.
# Códigos de saída: 0 ok · 1 falha.
set -uo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
. "$HERE/lib.sh" 2>/dev/null || . /opt/quasarfiles/lib.sh 2>/dev/null || { echo "::error:: lib.sh não encontrado"; exit 1; }
[[ $EUID -eq 0 ]] || { echo "::error:: rode como root"; exit 1; }
trap '' HUP

MODO="${1:-}"
[[ "$MODO" == uninstall || "$MODO" == desinstalar ]] && MODO="" # a ação pode vir como $1
travar
init_log desinstalar "$@"
PORTA="$(http_port)"

titulo "O que está instalado"
[[ -f "$UNIT" ]] && info "painel: $(systemctl is-active quasarfiles 2>/dev/null) ($(cat "$APP/VERSION" 2>/dev/null || echo '?'))" || info "painel: serviço não encontrado"
[[ -d "$APP" ]] && info "programa: $APP" || info "programa: não encontrado"
[[ -d "$DATA" ]] && info "dados do painel: $DATA"
[[ -d "$ETC" ]] && info "configuração: $ETC"
info "Samba: $(systemctl is-active smbd 2>/dev/null) — continua instalado e servindo os compartilhamentos"

if [[ -z "$MODO" && ! -t 0 ]]; then
  MODO=--simples
  info "sem terminal para perguntar: remoção simples (para apagar também os dados do painel, use --completa)"
fi
if [[ -z "$MODO" ]]; then
  echo
  echo "Como deseja remover o QuasarFiles?"
  echo "  1) Simples  — remove o painel; mantém administrador, configuração e cópias (reinstalar recupera tudo)"
  echo "  2) Completa — remove também os dados do painel (o Samba e os arquivos continuam)"
  read -rp "Escolha [1/2]: " op
  case "$op" in 1) MODO=--simples ;; 2) MODO=--completa ;; *) echo "opção inválida"; exit 1 ;; esac
fi
case "$MODO" in --simples|--completa) ;; *) erro "use --simples ou --completa"; exit 1 ;; esac
log "modo: $MODO"
if [[ "$MODO" == --completa && -t 0 ]]; then
  read -rp "Digite APAGAR para confirmar a remoção completa dos dados do painel: " conf
  [[ "$conf" == APAGAR ]] || { echo "cancelado"; log "cancelado pelo usuário"; exit 1; }
fi

# ---------------- remoção ----------------
titulo "Parando e removendo o painel"
if systemctl is-active --quiet quasarfiles; then run "painel parado" systemctl stop quasarfiles; fi
systemctl disable quasarfiles >/dev/null 2>&1
[[ -f "$UNIT" ]] && run "unidade systemd removida" rm -f "$UNIT"
run "systemd recarregado" systemctl daemon-reload
systemctl reset-failed quasarfiles >/dev/null 2>&1
[[ -f "$SUDOERS" ]] && run "regra sudo removida" rm -f "$SUDOERS"
rm -f /usr/local/bin/quasarfiles
[[ -d "$APP" ]] && apagar_pasta "$APP"

if [[ "$MODO" == --completa ]]; then
  titulo "Apagando os dados do painel"
  apagar_pasta "$DATA"
  apagar_pasta "$ETC"
  apagar_pasta "$ROOTST"
  [[ -d "$LOGDIR" ]] && info "registros dos scripts mantidos em $LOGDIR (apague à mão se quiser)"
  if id quasarfiles >/dev/null 2>&1; then run "usuário de sistema quasarfiles apagado" userdel quasarfiles; fi
fi

# ---------------- conferência ----------------
titulo "Conferindo a remoção"
[[ ! -f "$UNIT" ]] && ok "unidade systemd não existe mais" || erro "a unidade $UNIT ainda existe"
! pgrep -x quasarfiles >/dev/null && ok "nenhum processo quasarfiles rodando" || erro "ainda há processo quasarfiles rodando"
[[ "$(porta_dono "$PORTA" tcp)" != quasarfiles ]] && ok "porta $PORTA liberada" || erro "a porta $PORTA continua com o quasarfiles"
[[ ! -d "$APP" ]] && ok "programa removido" || erro "$APP ainda existe"
[[ ! -f "$SUDOERS" ]] && ok "regra sudo removida" || erro "$SUDOERS ainda existe"
systemctl is-active --quiet smbd && ok "Samba continua servindo os compartilhamentos" || aviso "o smbd não está ativo (confira: systemctl status smbd)"
[[ -f "$SMBCONF" ]] && ok "smb.conf mantido" || erro "$SMBCONF não existe"
if [[ "$MODO" == --completa ]]; then
  [[ ! -d "$DATA" && ! -d "$ETC" ]] && ok "dados e configuração do painel apagados" || erro "$DATA ou $ETC ainda existem"
  ! id quasarfiles >/dev/null 2>&1 && ok "usuário de sistema apagado" || erro "o usuário quasarfiles ainda existe"
else
  [[ -d "$DATA" ]] && ok "dados do painel mantidos em $DATA (reinstalar recupera o administrador)"
fi

if resumo; then
  echo; echo "${C_OK}QuasarFiles removido ($MODO). O Samba e os arquivos compartilhados continuam no servidor.${C_0}"; exit 0
fi
exit 1
