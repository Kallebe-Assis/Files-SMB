#!/bin/bash
# Remove o Files-SMB (o painel). O Samba continua instalado e servindo.
#
#   bash /opt/quasarfiles/desinstalar.sh             com terminal: pergunta o modo; sem terminal (Central): --simples
#   bash /opt/quasarfiles/desinstalar.sh --simples   remove o painel; mantém administrador, configuração e cópias
#   bash /opt/quasarfiles/desinstalar.sh --completa  remove também os dados do painel (admin, configuração, cópias)
#   REMOVER_DADOS=1 bash scripts/desinstalar.sh      o mesmo que --completa (padrão do Painel Origem)
#   bash /opt/quasarfiles/desinstalar.sh --apagar-arquivos
#                                                    --completa e também ESVAZIA as pastas compartilhadas. Só com
#                                                    terminal (backup oferecido e três confirmações) ou pelo painel
#
# Em qualquer modo continuam no servidor: o pacote samba, o smb.conf, os usuários do Samba, as cópias do smb.conf em
# /etc/samba/backups e os backups em /var/backups/files-smb.
# Códigos de saída: 0 ok · 1 falha.
set -uo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
. "$HERE/lib.sh" 2>/dev/null || . /opt/quasarfiles/lib.sh 2>/dev/null || { echo "::error:: lib.sh não encontrado"; exit 1; }
[[ $EUID -eq 0 ]] || { echo "::error:: rode como root"; exit 1; }
trap '' HUP

MODO="${1:-}"
[[ "$MODO" == uninstall || "$MODO" == desinstalar ]] && MODO="" # a ação pode vir como $1
[[ -z "$MODO" && "${REMOVER_DADOS:-}" == 1 ]] && MODO=--completa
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
  echo "Como deseja remover o Files-SMB?"
  echo "  1) Simples  — remove o painel; mantém administrador, configuração e cópias (reinstalar recupera tudo)"
  echo "  2) Completa — remove também os dados do painel (o Samba e os arquivos continuam)"
  read -rp "Escolha [1/2]: " op
  case "$op" in 1) MODO=--simples ;; 2) MODO=--completa ;; *) echo "opção inválida"; exit 1 ;; esac
fi
case "$MODO" in --simples|--completa|--apagar-arquivos) ;; *) erro "use --simples, --completa ou --apagar-arquivos"; exit 1 ;; esac
APAGAR_ARQUIVOS=0
if [[ "$MODO" == --apagar-arquivos ]]; then
  APAGAR_ARQUIVOS=1
  if [[ "${QF_CONFIRMADO_NO_PAINEL:-}" == 1 ]]; then
    info "exclusão dos arquivos confirmada por um administrador no painel"
  elif [[ ! -t 0 ]]; then
    erro "apagar os arquivos compartilhados exige confirmação: use o painel (Configurações → Servidor) ou rode este comando num terminal"
    exit 1
  else
    echo; echo "ATENÇÃO: tudo o que está nestas pastas compartilhadas será apagado, sem volta:"
    pastas_compartilhadas | while IFS= read -r p; do echo "  $p  ($(du -sh -- "$p" 2>/dev/null | cut -f1))"; done
    echo
    read -rp "Fazer um backup antes, com os arquivos? (S/n): " c
    if [[ ! "$c" =~ ^[nN] ]]; then
      read -rp "Pasta do backup [$PASTA_BACKUP]: " dest
      fazer_backup 1 "${dest:-$PASTA_BACKUP}" || { echo "Nada foi apagado."; exit 1; }
    fi
    read -rp "1 de 3. Digite o nome deste servidor ($(hostname)): " c
    [[ "$c" == "$(hostname)" ]] || { echo "Cancelado: nada foi apagado."; exit 1; }
    read -rp "2 de 3. Digite APAGAR ARQUIVOS: " c
    [[ "$c" == "APAGAR ARQUIVOS" ]] || { echo "Cancelado: nada foi apagado."; exit 1; }
    echo "3 de 3. Última chance: Ctrl+C cancela."
    for n in 10 9 8 7 6 5 4 3 2 1; do printf '\r  apagando em %2d s ' "$n"; sleep 1; done; echo
  fi
  MODO=--completa
fi
log "modo: $MODO"
if [[ "$MODO" == --completa && $APAGAR_ARQUIVOS -eq 0 && -t 0 ]]; then
  read -rp "Digite APAGAR para confirmar a remoção completa dos dados do painel: " conf
  [[ "$conf" == APAGAR ]] || { echo "cancelado"; log "cancelado pelo usuário"; exit 1; }
fi

# ---------------- remoção ----------------
if [[ $APAGAR_ARQUIVOS -eq 1 ]]; then
  titulo "Apagando os arquivos compartilhados"
  apagar_arquivos_compartilhados
  if (( FAILS )); then erro "o painel continua instalado: resolva o que está acima e tente de novo"; exit 1; fi
fi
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
  echo; echo "${C_OK}Files-SMB removido ($MODO). O Samba continua no servidor$([[ $APAGAR_ARQUIVOS -eq 1 ]] && echo "; as pastas compartilhadas ficaram vazias" || echo ", com os arquivos compartilhados").${C_0}"; exit 0
fi
exit 1
